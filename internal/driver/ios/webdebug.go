package ios

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	goios "github.com/danielpaulus/go-ios/ios"
	"github.com/danielpaulus/go-ios/ios/webinspector"
)

// The iPhone 「网页调试口」: a Chrome DevTools Protocol HTTP server on all
// interfaces (same shape as Android's adb-forwarded :9222 /json). External
// tools and agents on this Mac or another machine on the LAN use
// GET http://<host>:<port>/json to list inspectable WKWebView / Safari
// pages while Pinky holds the phone, then open webSocketDebuggerUrl and
// call Runtime.evaluate (or use the DevTools Console) to run JS. Pinky
// starts it automatically when the phone opens; it does not invent pages
// when Web Inspector is off on the phone. Binding 0.0.0.0 exposes the
// port on the local network. The CDP core listens on loopback; a proxy on
// 0.0.0.0 rewrites advertised WebSocket URLs to the client's host and the
// public proxy port (e.g. 9222), never the ephemeral loopback port, so
// other machines can open the same port they used for /json.
//
// Pinky is the CDP adapter: do not install or "swap" a third-party
// remotedebug-ios-webkit-adapter / ios-webkit-debug-proxy for this port.

const (
	webDebugDefaultPort = 9222
	webDebugBindHost    = "0.0.0.0"
	webDebugInnerHost   = "127.0.0.1"
	webDebugPortEnv     = "PINKY_IOS_CDP_PORT"
	webDebugRetry       = 5 * time.Second
)

var (
	webDebugPortsMu sync.Mutex
	webDebugPorts   = map[int]string{} // port -> device id
)

// webDebug holds one phone's CDP listen loop.
type webDebug struct {
	cancel context.CancelFunc
	mu     sync.Mutex
	addr   string // "http://0.0.0.0:9222" once listening
}

func (w *webDebug) setAddr(a string) {
	if w == nil {
		return
	}
	w.mu.Lock()
	w.addr = a
	w.mu.Unlock()
}

// Addr returns the listening URL, or "".
func (w *webDebug) Addr() string {
	if w == nil {
		return ""
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.addr
}

func (w *webDebug) stop() {
	if w == nil {
		return
	}
	w.mu.Lock()
	cancel := w.cancel
	w.cancel = nil
	w.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// startWebDebugPort begins serving the iPhone web debug port in the
// background on all interfaces. entry must reach com.apple.webinspector
// (USB or RSD). A simulator (DeviceID 0 and no RSD) is skipped. done is
// closed when the phone session ends.
func startWebDebugPort(entry goios.DeviceEntry, id string, done <-chan struct{}, log *slog.Logger) *webDebug {
	if entry.DeviceID == 0 && !entry.SupportsRsd() {
		return nil
	}
	if log == nil {
		log = slog.Default()
	}
	w := &webDebug{}
	ctx, cancel := context.WithCancel(context.Background())
	w.cancel = cancel
	go func() {
		defer cancel()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			default:
			}
			addr, err := serveWebDebug(ctx, entry, id, done, log)
			w.setAddr(addr)
			if err == nil || errors.Is(err, context.Canceled) {
				return
			}
			log.Warn("iphone: web debug port stopped; retrying", "device", id, "err", err)
			w.setAddr("")
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-time.After(webDebugRetry):
			}
		}
	}()
	return w
}

func serveWebDebug(ctx context.Context, entry goios.DeviceEntry, id string, done <-chan struct{}, log *slog.Logger) (string, error) {
	port, err := reserveWebDebugPort(id)
	if err != nil {
		return "", err
	}
	defer releaseWebDebugPort(port, id)

	cli, err := webinspector.New(entry)
	if err != nil {
		return "", err
	}
	connectCtx, cancelConnect := context.WithTimeout(ctx, 8*time.Second)
	cerr := cli.Connect(connectCtx)
	cancelConnect()
	if cerr != nil {
		cli.Close()
		return "", cerr
	}

	serveCtx, cancelServe := context.WithCancel(ctx)
	defer cancelServe()
	go func() {
		select {
		case <-done:
			cancelServe()
		case <-serveCtx.Done():
		}
	}()

	innerPort, err := reserveLoopbackPort()
	if err != nil {
		cli.Close()
		return "", err
	}

	server := webinspector.NewCDPServer(cli, webDebugInnerHost, innerPort)
	addr := "http://" + net.JoinHostPort(webDebugBindHost, strconv.Itoa(port))
	lan := webDebugLANURL(port)
	log.Info("iphone: web debug port listening",
		"device", id,
		"bind", addr,
		"url", lan,
		"name", "iPhone 网页调试口",
		"hint", "no third-party adapter; /json advertises ws on this public port (not the loopback CDP port); open webSocketDebuggerUrl then Runtime.evaluate; enable Settings > Safari > Advanced > Web Inspector on the phone, then reconnect if empty")

	errCh := make(chan error, 2)
	go func() {
		errCh <- server.Serve(serveCtx)
	}()
	go func() {
		errCh <- serveWebDebugProxy(serveCtx, port, innerPort)
	}()

	var serveErr error
	select {
	case serveErr = <-errCh:
	case <-serveCtx.Done():
		serveErr = serveCtx.Err()
	}
	cancelServe()
	cli.Close()
	// Drain the other goroutine's result without blocking forever.
	select {
	case <-errCh:
	case <-time.After(2 * time.Second):
	}
	if errors.Is(serveErr, context.Canceled) || errors.Is(serveErr, http.ErrServerClosed) {
		return addr, nil
	}
	return addr, serveErr
}

// clientHostHeader carries the caller's Host across ReverseProxy's
// Director, which rewrites r.Host to the loopback CDP address.
const clientHostHeader = "X-Pinky-WebDebug-Client-Host"

// serveWebDebugProxy listens on 0.0.0.0:publicPort and forwards to the
// loopback CDP server, rewriting advertised WebSocket URLs to the
// caller's host and publicPort (never the ephemeral inner port) so
// Runtime.evaluate clients on the LAN connect through one public port.
func serveWebDebugProxy(ctx context.Context, publicPort, innerPort int) error {
	inner := &url.URL{Scheme: "http", Host: net.JoinHostPort(webDebugInnerHost, strconv.Itoa(innerPort))}
	innerHostPort := inner.Host
	proxy := httputil.NewSingleHostReverseProxy(inner)
	proxy.FlushInterval = -1 // stream WebSocket frames without buffering
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		http.Error(w, err.Error(), http.StatusBadGateway)
	}
	origDirector := proxy.Director
	proxy.Director = func(r *http.Request) {
		// Capture before SingleHostReverseProxy overwrites Host with the inner CDP.
		if r.Header.Get(clientHostHeader) == "" && r.Host != "" {
			r.Header.Set(clientHostHeader, r.Host)
		}
		origDirector(r)
		r.Host = inner.Host
	}
	proxy.ModifyResponse = func(resp *http.Response) error {
		path := resp.Request.URL.Path
		if path != "/json" && path != "/json/list" && path != "/json/version" {
			return nil
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return err
		}
		clientHost := resp.Request.Header.Get(clientHostHeader)
		adv := advertiseHostPort(clientHost, publicPort)
		rewritten := rewriteCDPAdvertiseURLs(body, innerHostPort, adv)
		resp.Body = io.NopCloser(bytes.NewReader(rewritten))
		resp.ContentLength = int64(len(rewritten))
		resp.Header.Set("Content-Length", strconv.Itoa(len(rewritten)))
		resp.Header.Del("Content-Encoding")
		return nil
	}

	srv := &http.Server{
		Addr:    net.JoinHostPort(webDebugBindHost, strconv.Itoa(publicPort)),
		Handler: proxy,
	}
	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.ListenAndServe()
	}()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
		err := <-errCh
		if err == nil || errors.Is(err, http.ErrServerClosed) {
			return ctx.Err()
		}
		return err
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

// advertiseHostPort builds host:publicPort for webSocketDebuggerUrl.
// clientHost is the Host the client used to reach the public proxy
// (before Director rewrote it to the loopback CDP). The port is always
// publicPort — never an ephemeral inner port like 56109.
func advertiseHostPort(clientHost string, publicPort int) string {
	fallback := net.JoinHostPort("127.0.0.1", strconv.Itoa(publicPort))
	host := strings.TrimSpace(clientHost)
	if host == "" {
		return fallback
	}
	h, _, err := net.SplitHostPort(host)
	if err != nil {
		h = host
	}
	if h == "" || h == "0.0.0.0" || h == "::" || h == "[::]" {
		h = "127.0.0.1"
	}
	return net.JoinHostPort(h, strconv.Itoa(publicPort))
}

// rewriteCDPAdvertiseURLs replaces the inner loopback advertise address
// with the public one so /json never hands out ws://0.0.0.0 or the
// ephemeral inner port clients cannot reach on the LAN.
func rewriteCDPAdvertiseURLs(body []byte, innerHostPort, advertiseHostPort string) []byte {
	if len(body) == 0 || advertiseHostPort == "" {
		return body
	}
	s := string(body)
	if innerHostPort != "" {
		s = strings.ReplaceAll(s, innerHostPort, advertiseHostPort)
	}
	// Belt-and-suspenders if a build ever advertised the bind any-address.
	s = strings.ReplaceAll(s, "ws://0.0.0.0:", "ws://"+stripPort(advertiseHostPort)+":")
	s = strings.ReplaceAll(s, "ws://[::]:", "ws://"+stripPort(advertiseHostPort)+":")
	return []byte(s)
}

func stripPort(hostPort string) string {
	h, _, err := net.SplitHostPort(hostPort)
	if err != nil {
		return hostPort
	}
	return h
}

func reserveLoopbackPort() (int, error) {
	ln, err := net.Listen("tcp", net.JoinHostPort(webDebugInnerHost, "0"))
	if err != nil {
		return 0, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	return port, nil
}

func reserveWebDebugPort(id string) (int, error) {
	preferred := webDebugDefaultPort
	if s := strings.TrimSpace(os.Getenv(webDebugPortEnv)); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 65535 {
			return 0, fmt.Errorf("%s=%q: want a TCP port", webDebugPortEnv, s)
		}
		preferred = n
	}
	webDebugPortsMu.Lock()
	defer webDebugPortsMu.Unlock()
	for p := preferred; p < preferred+20; p++ {
		if owner, ok := webDebugPorts[p]; ok && owner != id {
			continue
		}
		ln, err := net.Listen("tcp", net.JoinHostPort(webDebugBindHost, strconv.Itoa(p)))
		if err != nil {
			continue
		}
		ln.Close()
		webDebugPorts[p] = id
		return p, nil
	}
	return 0, fmt.Errorf("no free port for iPhone web debug near %d", preferred)
}

func releaseWebDebugPort(port int, id string) {
	webDebugPortsMu.Lock()
	defer webDebugPortsMu.Unlock()
	if webDebugPorts[port] == id {
		delete(webDebugPorts, port)
	}
}

// webDebugLANURL is how another machine on the LAN should open the port.
// When no non-loopback IPv4 is known, the host is left as a placeholder.
func webDebugLANURL(port int) string {
	if ip := firstLANIPv4(); ip != "" {
		return "http://" + net.JoinHostPort(ip, strconv.Itoa(port))
	}
	return fmt.Sprintf("http://<Mac-LAN-IP>:%d", port)
}

func firstLANIPv4() string {
	ifs, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, iface := range ifs {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ip, ok := addrIPv4(a)
			if !ok || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsMulticast() || ip.IsUnspecified() {
				continue
			}
			return ip.String()
		}
	}
	return ""
}

func addrIPv4(a net.Addr) (net.IP, bool) {
	switch v := a.(type) {
	case *net.IPNet:
		if v.IP == nil {
			return nil, false
		}
		ip := v.IP.To4()
		return ip, ip != nil
	case *net.IPAddr:
		if v.IP == nil {
			return nil, false
		}
		ip := v.IP.To4()
		return ip, ip != nil
	default:
		return nil, false
	}
}
