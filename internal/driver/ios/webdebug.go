package ios

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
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
// pages while Pinky holds the phone. Pinky starts it automatically when
// the phone opens; it does not invent pages when Web Inspector is off
// on the phone. Binding 0.0.0.0 exposes the port on the local network.

const (
	webDebugDefaultPort = 9222
	webDebugBindHost    = "0.0.0.0"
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

	server := webinspector.NewCDPServer(cli, webDebugBindHost, port)
	addr := "http://" + server.Addr()
	lan := webDebugLANURL(port)
	log.Info("iphone: web debug port listening",
		"device", id,
		"bind", addr,
		"url", lan,
		"name", "iPhone 网页调试口",
		"hint", "reachable on the LAN; other machines use http://<Mac-LAN-IP>:<port>/json; enable Settings > Safari > Advanced > Web Inspector on the phone, then reconnect if empty")
	err = server.Serve(serveCtx)
	cli.Close()
	if errors.Is(err, context.Canceled) {
		return addr, nil
	}
	return addr, err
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
