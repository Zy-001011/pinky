package ios

import (
	"bufio"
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
// DevTools WebSockets are bridged exclusively: the proxy dials the inner
// CDP first, upgrades the client only after the upstream is ready (101
// headers only — never Response.Write with Body, which would stream the
// WebSocket as an HTTP body), copies frames both ways, and on client close
// tears down the upstream so the next attach can Runtime.evaluate again.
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

// clientHostHeader carries the c// clientHostHeader carries the caller's Host across ReverseProxy's
// Director, which rewrites r.Host to the loopback CDP address.
const clientHostHeader = "X-Pinky-WebDebug-Client-Host"

// serveWebDebugProxy listens on 0.0.0.0:publicPort. /json* is reverse-
// proxied with Host rewrite. /devtools/* is an exclusive WebSocket bridge:
// dial the inner CDP first (so dial/upgrade failures become HTTP errors
// before the client sees 101), copy until either side closes, then close
// the upstream so go-ios can release the phone inspector session.
func serveWebDebugProxy(ctx context.Context, publicPort, innerPort int) error {
	upstream := &webDebugUpstream{host: net.JoinHostPort(webDebugInnerHost, strconv.Itoa(innerPort))}
	var sessionMu sync.Mutex

	jsonProxy := newWebDebugJSONProxy(upstream, publicPort)
	mux := http.NewServeMux()
	mux.HandleFunc("/json", jsonProxy.ServeHTTP)
	mux.HandleFunc("/json/", jsonProxy.ServeHTTP)
	mux.HandleFunc("/json/list", jsonProxy.ServeHTTP)
	mux.HandleFunc("/json/version", jsonProxy.ServeHTTP)
	mux.HandleFunc("/devtools/", func(w http.ResponseWriter, r *http.Request) {
		handleWebDebugDevtools(w, r, upstream, &sessionMu)
	})
	mux.HandleFunc("/", jsonProxy.ServeHTTP)

	srv := &http.Server{
		Addr:    net.JoinHostPort(webDebugBindHost, strconv.Itoa(publicPort)),
		Handler: mux,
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

type webDebugUpstream struct {
	mu   sync.RWMutex
	host string
}

func (u *webDebugUpstream) HostPort() string {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return u.host
}

func newWebDebugJSONProxy(upstream *webDebugUpstream, publicPort int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		innerHost := upstream.HostPort()
		if innerHost == "" {
			http.Error(w, "iPhone web debug upstream not ready", http.StatusBadGateway)
			return
		}
		inner := &url.URL{Scheme: "http", Host: innerHost}
		proxy := httputil.NewSingleHostReverseProxy(inner)
		proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
			http.Error(w, err.Error(), http.StatusBadGateway)
		}
		origDirector := proxy.Director
		proxy.Director = func(req *http.Request) {
			if req.Header.Get(clientHostHeader) == "" && req.Host != "" {
				req.Header.Set(clientHostHeader, req.Host)
			}
			origDirector(req)
			req.Host = inner.Host
			req.URL.Host = inner.Host
			req.URL.Scheme = "http"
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
			rewritten := rewriteCDPAdvertiseURLs(body, innerHost, adv)
			resp.Body = io.NopCloser(bytes.NewReader(rewritten))
			resp.ContentLength = int64(len(rewritten))
			resp.Header.Set("Content-Length", strconv.Itoa(len(rewritten)))
			resp.Header.Del("Content-Encoding")
			return nil
		}
		proxy.ServeHTTP(w, r)
	})
}

func isWebSocketRequest(r *http.Request) bool {
	return strings.EqualFold(r.Header.Get("Upgrade"), "websocket") &&
		strings.Contains(strings.ToLower(r.Header.Get("Connection")), "upgrade")
}

func handleWebDebugDevtools(w http.ResponseWriter, r *http.Request, upstream *webDebugUpstream, sessionMu *sync.Mutex) {
	if !isWebSocketRequest(r) {
		http.Error(w, "WebSocket upgrade required for /devtools/", http.StatusBadRequest)
		return
	}
	if !sessionMu.TryLock() {
		http.Error(w, "iPhone web debug session busy; disconnect the other DevTools client first", http.StatusConflict)
		return
	}
	defer sessionMu.Unlock()

	innerHost := upstream.HostPort()
	if innerHost == "" {
		http.Error(w, "iPhone web debug upstream not ready", http.StatusBadGateway)
		return
	}

	upConn, upResp, err := dialWebDebugUpstream(r, innerHost)
	if err != nil {
		http.Error(w, "upstream CDP WebSocket failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer upConn.Close()

	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "response does not support hijacking", http.StatusInternalServerError)
		return
	}
	clientConn, clientBuf, err := hj.Hijack()
	if err != nil {
		return
	}
	defer clientConn.Close()

	// Match net/http ReverseProxy.handleUpgradeResponse: write the 101
	// headers only. Leaving a real Body set makes Response.Write peek/stream
	// the WebSocket as an HTTP body, which steals upstream frames and blocks
	// before the bidirectional copy starts — client sees ws open but
	// Runtime.evaluate never reaches the phone.
	upResp.Body = nil
	if err := upResp.Write(clientBuf); err != nil {
		return
	}
	if err := clientBuf.Flush(); err != nil {
		return
	}

	errCh := make(chan error, 2)
	// Upstream → client: write the raw conn so small CDP frames are not
	// stuck in bufio.Writer. Client → upstream: read clientBuf so any
	// bytes already buffered by Hijack are not dropped.
	go func() {
		errCh <- copyWebDebugBytes(clientConn, upConn)
	}()
	go func() {
		errCh <- copyWebDebugBytes(upConn, clientBuf)
	}()
	<-errCh
	_ = clientConn.Close()
	_ = upConn.Close()
	select {
	case <-errCh:
	case <-time.After(2 * time.Second):
	}
}

func dialWebDebugUpstream(r *http.Request, innerHost string) (net.Conn, *http.Response, error) {
	dialer := net.Dialer{Timeout: 5 * time.Second}
	conn, err := dialer.Dial("tcp", innerHost)
	if err != nil {
		return nil, nil, err
	}
	req := &http.Request{
		Method:     http.MethodGet,
		URL:        &url.URL{Scheme: "http", Host: innerHost, Path: r.URL.Path, RawQuery: r.URL.RawQuery},
		Host:       innerHost,
		Header:     http.Header{},
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
	}
	for _, k := range []string{
		"Upgrade", "Connection", "Sec-WebSocket-Version", "Sec-WebSocket-Key",
		"Sec-WebSocket-Protocol", "Sec-WebSocket-Extensions", "Origin",
	} {
		if v := r.Header.Get(k); v != "" {
			req.Header.Set(k, v)
		}
	}
	if req.Header.Get("Upgrade") == "" {
		req.Header.Set("Upgrade", "websocket")
	}
	if req.Header.Get("Connection") == "" {
		req.Header.Set("Connection", "Upgrade")
	}
	if err := req.Write(conn); err != nil {
		conn.Close()
		return nil, nil, err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		conn.Close()
		return nil, nil, err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		resp.Body.Close()
		conn.Close()
		msg := strings.TrimSpace(string(body))
		if msg == "" {
			msg = resp.Status
		}
		return nil, nil, fmt.Errorf("%s", msg)
	}
	// Always keep the bufio.Reader in front of conn. ReadResponse may have
	// buffered the first WebSocket frame (go-ios often pushes CDP events
	// right after Upgrade); dropping br would lose those bytes.
	// Detach Body without Close: for a 101 from ReadResponse, Body reads
	// the same br, and Closing it is unnecessary (and unsafe if a closer
	// ever wrapped the TCP conn). Caller must nil Body before Write.
	resp.Body = http.NoBody
	return &webDebugBufConn{Conn: conn, r: br}, resp, nil
}

type webDebugBufConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *webDebugBufConn) Read(p []byte) (int, error) { return c.r.Read(p) }

func copyWebDebugBytes(dst io.Writer, src io.Reader) error {
	_, err := io.Copy(dst, src)
	return err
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
