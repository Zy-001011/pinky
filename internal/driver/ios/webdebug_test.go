package ios

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	goios "github.com/danielpaulus/go-ios/ios"
	"github.com/gorilla/websocket"
)

func goiosDeviceZero() goios.DeviceEntry {
	return goios.DeviceEntry{}
}

func TestWebDebugBindsAllInterfaces(t *testing.T) {
	if webDebugBindHost != "0.0.0.0" {
		t.Fatalf("webDebugBindHost = %q, want 0.0.0.0 so other machines can reach the port", webDebugBindHost)
	}
}

func TestReserveWebDebugPortDefault(t *testing.T) {
	t.Setenv(webDebugPortEnv, "")
	id := "udid-test-a"
	p, err := reserveWebDebugPort(id)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseWebDebugPort(p, id)
	if p != webDebugDefaultPort {
		t.Fatalf("port = %d, want %d", p, webDebugDefaultPort)
	}
	// Same id may re-reserve the same port.
	p2, err := reserveWebDebugPort(id)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseWebDebugPort(p2, id)
	if p2 != p {
		t.Fatalf("second reserve = %d, want %d", p2, p)
	}
}

func TestReserveWebDebugPortSkipsTaken(t *testing.T) {
	t.Setenv(webDebugPortEnv, "")
	// Probe the same bind as production (all interfaces), not only loopback.
	ln, err := net.Listen("tcp", net.JoinHostPort(webDebugBindHost, "9222"))
	if err != nil {
		t.Skip("9222 busy in an unexpected way:", err)
	}
	defer ln.Close()
	id := "udid-test-b"
	p, err := reserveWebDebugPort(id)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseWebDebugPort(p, id)
	if p == 9222 {
		t.Fatal("reserved busy 9222")
	}
	if p < 9223 || p > 9241 {
		t.Fatalf("port = %d, want next free near 9222", p)
	}
}

func TestReserveWebDebugPortEnv(t *testing.T) {
	t.Setenv(webDebugPortEnv, "19333")
	id := "udid-test-c"
	p, err := reserveWebDebugPort(id)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseWebDebugPort(p, id)
	if p != 19333 {
		t.Fatalf("port = %d, want 19333 from %s", p, webDebugPortEnv)
	}
}

func TestReserveWebDebugPortBadEnv(t *testing.T) {
	t.Setenv(webDebugPortEnv, "nope")
	if _, err := reserveWebDebugPort("x"); err == nil {
		t.Fatal("want error for bad env")
	}
	os.Unsetenv(webDebugPortEnv)
}

func TestStartWebDebugPortSkipsSimulator(t *testing.T) {
	w := startWebDebugPort(goiosDeviceZero(), "sim", make(chan struct{}), nil)
	if w != nil {
		t.Fatal("simulator should not get a web debug port")
	}
}

func TestWebDebugLANURL(t *testing.T) {
	u := webDebugLANURL(9222)
	if !strings.Contains(u, ":9222") {
		t.Fatalf("LAN url %q missing port 9222", u)
	}
	if strings.Contains(u, "127.0.0.1") {
		t.Fatalf("LAN url %q should not use loopback", u)
	}
	if ip := firstLANIPv4(); ip != "" {
		want := "http://" + net.JoinHostPort(ip, "9222")
		if u != want {
			t.Fatalf("LAN url = %q, want %q", u, want)
		}
	} else if u != "http://<Mac-LAN-IP>:9222" {
		t.Fatalf("no LAN IP: url = %q", u)
	}
}

func TestAddrIPv4RejectsLoopback(t *testing.T) {
	ip, ok := addrIPv4(&net.IPNet{IP: net.ParseIP("127.0.0.1"), Mask: net.CIDRMask(8, 32)})
	if !ok {
		t.Fatal("expected parsed 127.0.0.1")
	}
	if !ip.IsLoopback() {
		t.Fatalf("%v should be loopback (firstLANIPv4 skips it)", ip)
	}
	if _, ok := addrIPv4(&net.IPNet{IP: net.ParseIP("::1"), Mask: net.CIDRMask(128, 128)}); ok {
		t.Fatal("IPv6 should not convert to IPv4")
	}
}

func TestAdvertiseHostPort(t *testing.T) {
	if got := advertiseHostPort("192.168.1.20:9222", 9222); got != "192.168.1.20:9222" {
		t.Fatalf("got %q", got)
	}
	if got := advertiseHostPort("127.0.0.1:9222", 9222); got != "127.0.0.1:9222" {
		t.Fatalf("got %q", got)
	}
	// Client Host must never leak an inner ephemeral port into the advertise URL.
	if got := advertiseHostPort("127.0.0.1:56109", 9222); got != "127.0.0.1:9222" {
		t.Fatalf("inner port leaked: %q", got)
	}
	if got := advertiseHostPort("0.0.0.0:9222", 9222); got != "127.0.0.1:9222" {
		t.Fatalf("0.0.0.0 advertise = %q, want loopback", got)
	}
	if got := advertiseHostPort("mac.local", 9222); got != "mac.local:9222" {
		t.Fatalf("host without port = %q", got)
	}
	if got := advertiseHostPort("192.168.1.8:56109", 9222); got != "192.168.1.8:9222" {
		t.Fatalf("LAN host with inner port = %q", got)
	}
	if got := advertiseHostPort("", 9222); got != "127.0.0.1:9222" {
		t.Fatalf("empty = %q", got)
	}
}

func TestRewriteCDPAdvertiseURLs(t *testing.T) {
	in := []byte(`[{"webSocketDebuggerUrl":"ws://127.0.0.1:56109/devtools/page/2","devtoolsFrontendUrl":"/devtools/inspector.html?ws=127.0.0.1:56109/devtools/page/2"}]`)
	out := rewriteCDPAdvertiseURLs(in, "127.0.0.1:56109", "192.168.1.8:9222")
	s := string(out)
	if strings.Contains(s, "56109") {
		t.Fatalf("inner port left in %s", s)
	}
	if !strings.Contains(s, `ws://192.168.1.8:9222/devtools/page/2`) {
		t.Fatalf("missing rewritten ws url in %s", s)
	}
	if !strings.Contains(s, "ws=192.168.1.8:9222/devtools/page/2") {
		t.Fatalf("devtoolsFrontendUrl not rewritten: %s", s)
	}
}

// TestWebDebugProxyRewritesJSONPublicPort is the 103 regression: /json through
// the public bind must advertise the public port, not the loopback CDP port.
func TestWebDebugProxyRewritesJSONPublicPort(t *testing.T) {
	innerBody := []byte(`[{"description":"","id":"2","title":"首页","type":"page","url":"file:///app/www/main.html","webSocketDebuggerUrl":"ws://127.0.0.1:PLACEHOLDER/devtools/page/2","devtoolsFrontendUrl":"/devtools/inspector.html?ws=127.0.0.1:PLACEHOLDER/devtools/page/2"}]`)

	innerLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer innerLn.Close()
	innerPort := innerLn.Addr().(*net.TCPAddr).Port
	innerBody = bytes.ReplaceAll(innerBody, []byte("PLACEHOLDER"), []byte(strconv.Itoa(innerPort)))

	innerMux := http.NewServeMux()
	innerMux.HandleFunc("/json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(innerBody)
	})
	innerMux.HandleFunc("/json/list", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(innerBody)
	})
	wsHit := make(chan struct{}, 1)
	innerMux.HandleFunc("/devtools/page/", func(w http.ResponseWriter, r *http.Request) {
		if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			http.Error(w, "want websocket", http.StatusBadRequest)
			return
		}
		hj, ok := w.(http.Hijacker)
		if !ok {
			http.Error(w, "no hijack", 500)
			return
		}
		conn, bufrw, err := hj.Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = bufrw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
		_ = bufrw.Flush()
		select {
		case wsHit <- struct{}{}:
		default:
		}
		// keep briefly so the client can observe the upgrade
		time.Sleep(50 * time.Millisecond)
	})
	innerSrv := &http.Server{Handler: innerMux}
	go innerSrv.Serve(innerLn)
	defer innerSrv.Close()

	publicLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	publicPort := publicLn.Addr().(*net.TCPAddr).Port
	publicLn.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() { errCh <- serveWebDebugProxy(ctx, publicPort, innerPort, nil) }()
	// wait until public port accepts
	deadline := time.Now().Add(2 * time.Second)
	for {
		c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(publicPort)), 50*time.Millisecond)
		if err == nil {
			c.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("public proxy never listened:", err)
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Local-style Host
	resp, err := http.Get("http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(publicPort)) + "/json")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status %d body %s", resp.StatusCode, body)
	}
	s := string(body)
	if strings.Contains(s, strconv.Itoa(innerPort)) {
		t.Fatalf("public /json still advertises inner port %d: %s", innerPort, s)
	}
	wantWS := "ws://127.0.0.1:" + strconv.Itoa(publicPort) + "/devtools/page/2"
	if !strings.Contains(s, wantWS) {
		t.Fatalf("want %s in %s", wantWS, s)
	}
	var targets []map[string]any
	if err := json.Unmarshal(body, &targets); err != nil {
		t.Fatal(err)
	}
	if len(targets) != 1 {
		t.Fatalf("targets = %d", len(targets))
	}

	// LAN-style Host header (other machine curling Mac-LAN-IP:9222)
	req, err := http.NewRequest("GET", "http://"+net.JoinHostPort("127.0.0.1", strconv.Itoa(publicPort))+"/json/list", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "192.168.55.10:" + strconv.Itoa(publicPort)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	s = string(body)
	if strings.Contains(s, strconv.Itoa(innerPort)) {
		t.Fatalf("LAN /json/list still has inner port: %s", s)
	}
	wantLAN := "ws://192.168.55.10:" + strconv.Itoa(publicPort) + "/devtools/page/2"
	if !strings.Contains(s, wantLAN) {
		t.Fatalf("want %s in %s", wantLAN, s)
	}

	// WebSocket through the public port must reach the inner page handler.
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(publicPort)), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, err = io.WriteString(conn, "GET /devtools/page/2 HTTP/1.1\r\nHost: 127.0.0.1:"+strconv.Itoa(publicPort)+"\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n\r\n")
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 256)
	n, _ := conn.Read(buf)
	if !strings.Contains(string(buf[:n]), "101") {
		t.Fatalf("want 101 upgrade, got %q", string(buf[:n]))
	}
	select {
	case <-wsHit:
	case <-time.After(2 * time.Second):
		t.Fatal("websocket did not reach inner CDP")
	}

	cancel()
	select {
	case <-errCh:
	case <-time.After(3 * time.Second):
	}
}

// wsDialerForTest avoids http.ProxyFromEnvironment. Box/CI egress proxy
// vars can make gorilla DefaultDialer open a second connect, so the Dial
// the test sees is a 409 from the exclusive session lock rather than the
// real handshake.
func wsDialerForTest() *websocket.Dialer {
	return &websocket.Dialer{
		Proxy:            nil,
		HandshakeTimeout: 5 * time.Second,
	}
}

// TestWebDebugProxyReleasesUpstreamOnClientClose is the 104 session-leak
// regression: after the client disconnects, a new client must get a working
// forwarded WebSocket (not a silent Runtime.evaluate timeout).
func TestWebDebugProxyReleasesUpstreamOnClientClose(t *testing.T) {
	innerLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer innerLn.Close()
	innerPort := innerLn.Addr().(*net.TCPAddr).Port

	var mu sync.Mutex
	active := 0
	sessions := 0
	innerMux := http.NewServeMux()
	innerMux.HandleFunc("/devtools/page/", func(w http.ResponseWriter, r *http.Request) {
		if !isWebSocketRequest(r) {
			http.Error(w, "want websocket", http.StatusBadRequest)
			return
		}
		mu.Lock()
		if active > 0 {
			mu.Unlock()
			http.Error(w, "iPhone web inspector session busy; disconnect the other DevTools client first", http.StatusConflict)
			return
		}
		active++
		sessions++
		my := sessions
		mu.Unlock()
		defer func() {
			mu.Lock()
			active--
			mu.Unlock()
		}()

		upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		_ = ws.WriteJSON(map[string]any{"session": my, "ok": true})
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				return
			}
		}
	})
	innerSrv := &http.Server{Handler: innerMux}
	go innerSrv.Serve(innerLn)
	defer innerSrv.Close()

	publicLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	publicPort := publicLn.Addr().(*net.TCPAddr).Port
	publicLn.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() { errCh <- serveWebDebugProxy(ctx, publicPort, innerPort, nil) }()
	waitTCP(t, "127.0.0.1", publicPort)

	dialClient := func() *websocket.Conn {
		u := "ws://127.0.0.1:" + strconv.Itoa(publicPort) + "/devtools/page/2"
		c, resp, err := wsDialerForTest().Dial(u, nil)
		if err != nil {
			t.Fatalf("dial: %v resp=%v", err, resp)
		}
		return c
	}

	c1 := dialClient()
	var msg1 map[string]any
	if err := c1.ReadJSON(&msg1); err != nil {
		t.Fatal(err)
	}
	if n, ok := msg1["session"].(float64); !ok || n != 1 {
		t.Fatalf("first session = %#v", msg1["session"])
	}
	_ = c1.Close()
	// Wait until upstream released and the outer exclusive lock is free.
	deadline := time.Now().Add(3 * time.Second)
	for {
		mu.Lock()
		a := active
		mu.Unlock()
		if a == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("upstream still active after client close")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// handleWebDebugDevtools holds sessionMu until both copy goroutines
	// finish after Close; give that a moment before the next dial.
	time.Sleep(100 * time.Millisecond)

	c2 := dialClient()
	defer c2.Close()
	var msg2 map[string]any
	if err := c2.ReadJSON(&msg2); err != nil {
		t.Fatal("second client should work after release:", err)
	}
	n, _ := msg2["session"].(float64)
	if n != 2 {
		t.Fatalf("second session = %#v, want 2", msg2["session"])
	}

	cancel()
	select {
	case <-errCh:
	case <-time.After(3 * time.Second):
	}
}

func TestWebDebugProxyUpstreamBusyForceSteals(t *testing.T) {
	innerLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer innerLn.Close()
	innerPort := innerLn.Addr().(*net.TCPAddr).Port

	var mu sync.Mutex
	sessions := 0
	innerMux := http.NewServeMux()
	innerMux.HandleFunc("/devtools/page/", func(w http.ResponseWriter, r *http.Request) {
		upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		mu.Lock()
		sessions++
		n := sessions
		mu.Unlock()
		_ = ws.WriteJSON(map[string]any{"session": n})
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				return
			}
		}
	})
	innerSrv := &http.Server{Handler: innerMux}
	go innerSrv.Serve(innerLn)
	defer innerSrv.Close()

	publicLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	publicPort := publicLn.Addr().(*net.TCPAddr).Port
	publicLn.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go serveWebDebugProxy(ctx, publicPort, innerPort, nil)
	waitTCP(t, "127.0.0.1", publicPort)

	u := "ws://127.0.0.1:" + strconv.Itoa(publicPort) + "/devtools/page/2"
	c1, _, err := wsDialerForTest().Dial(u, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c1.Close()
	var msg1 map[string]any
	if err := c1.ReadJSON(&msg1); err != nil {
		t.Fatal(err)
	}

	// Second dial while first is still open: outer bridge force-closes the
	// stuck first session so LAN clients are not stuck on HTTP 502
	// "session busy" until Pinky restarts.
	c2, resp, err := wsDialerForTest().Dial(u, nil)
	if err != nil {
		t.Fatalf("second dial should recover by force-stealing, got err=%v resp=%v", err, resp)
	}
	defer c2.Close()
	var msg2 map[string]any
	if err := c2.ReadJSON(&msg2); err != nil {
		t.Fatal(err)
	}
	if msg2["session"] == nil {
		t.Fatalf("second session = %#v", msg2)
	}

	cancel()
}

func TestWebDebugProxyUpstreamDialFailureReturnsError(t *testing.T) {
	// Point proxy at a closed port so dial fails before client upgrade.
	publicLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	publicPort := publicLn.Addr().(*net.TCPAddr).Port
	publicLn.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go serveWebDebugProxy(ctx, publicPort, 1, nil) // 127.0.0.1:1 should refuse
	waitTCP(t, "127.0.0.1", publicPort)

	u := "ws://127.0.0.1:" + strconv.Itoa(publicPort) + "/devtools/page/2"
	_, resp, err := wsDialerForTest().Dial(u, nil)
	if err == nil {
		t.Fatal("expected dial failure")
	}
	if resp == nil || resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("want 502, got err=%v resp=%v", err, resp)
	}
	cancel()
}

// TestWebDebugProxyCDPEvaluateRoundTrip proves the hijacked byte bridge
// forwards CDP JSON-RPC both ways. The inner CDP pushes an event immediately
// after Upgrade (like go-ios); a buggy Response.Write that still has Body set
// would steal that stream and never forward the client's Runtime.evaluate.
func TestWebDebugProxyCDPEvaluateRoundTrip(t *testing.T) {
	innerLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer innerLn.Close()
	innerPort := innerLn.Addr().(*net.TCPAddr).Port

	var mu sync.Mutex
	active := 0
	innerMux := http.NewServeMux()
	innerMux.HandleFunc("/devtools/page/", func(w http.ResponseWriter, r *http.Request) {
		if !isWebSocketRequest(r) {
			http.Error(w, "want websocket", http.StatusBadRequest)
			return
		}
		mu.Lock()
		if active > 0 {
			mu.Unlock()
			http.Error(w, "busy", http.StatusConflict)
			return
		}
		active++
		mu.Unlock()
		defer func() {
			mu.Lock()
			active--
			mu.Unlock()
		}()

		upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()

		// Immediate upstream event — must not trap the proxy's 101 Write.
		_ = ws.WriteJSON(map[string]any{
			"method": "Runtime.executionContextCreated",
			"params": map[string]any{"context": map[string]any{"id": 1}},
		})

		for {
			var req map[string]any
			if err := ws.ReadJSON(&req); err != nil {
				return
			}
			method, _ := req["method"].(string)
			id := req["id"]
			if method == "Runtime.evaluate" {
				params, _ := req["params"].(map[string]any)
				expr, _ := params["expression"].(string)
				_ = ws.WriteJSON(map[string]any{
					"id": id,
					"result": map[string]any{
						"result": map[string]any{
							"type":        "number",
							"value":       2,
							"description": expr,
						},
					},
				})
				continue
			}
			_ = ws.WriteJSON(map[string]any{"id": id, "result": map[string]any{}})
		}
	})
	innerSrv := &http.Server{Handler: innerMux}
	go innerSrv.Serve(innerLn)
	defer innerSrv.Close()

	publicLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	publicPort := publicLn.Addr().(*net.TCPAddr).Port
	publicLn.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go serveWebDebugProxy(ctx, publicPort, innerPort, nil)
	waitTCP(t, "127.0.0.1", publicPort)

	evaluate := func(label string) {
		t.Helper()
		u := "ws://127.0.0.1:" + strconv.Itoa(publicPort) + "/devtools/page/2"
		c, resp, err := wsDialerForTest().Dial(u, nil)
		if err != nil {
			t.Fatalf("%s dial: %v resp=%v", label, err, resp)
		}
		defer c.Close()
		_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
		_ = c.SetWriteDeadline(time.Now().Add(3 * time.Second))

		// May receive the pushed event first.
		gotResult := false
		deadline := time.Now().Add(3 * time.Second)
		if err := c.WriteJSON(map[string]any{
			"id":     1,
			"method": "Runtime.evaluate",
			"params": map[string]any{"expression": "1+1", "returnByValue": true},
		}); err != nil {
			t.Fatalf("%s write evaluate: %v", label, err)
		}
		for time.Now().Before(deadline) {
			var msg map[string]any
			if err := c.ReadJSON(&msg); err != nil {
				t.Fatalf("%s read: %v (evaluate must round-trip; handshake-only is not enough)", label, err)
			}
			if msg["method"] == "Runtime.executionContextCreated" {
				continue
			}
			if id, ok := msg["id"].(float64); ok && id == 1 {
				result, _ := msg["result"].(map[string]any)
				inner, _ := result["result"].(map[string]any)
				if inner["value"] != float64(2) && inner["value"] != 2 {
					t.Fatalf("%s evaluate result = %#v", label, msg)
				}
				gotResult = true
				break
			}
		}
		if !gotResult {
			t.Fatalf("%s: no Runtime.evaluate response", label)
		}
	}

	evaluate("first")
	deadline := time.Now().Add(3 * time.Second)
	for {
		mu.Lock()
		a := active
		mu.Unlock()
		if a == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("upstream still active after first client close")
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	evaluate("second")
	cancel()
}

func waitTCP(t *testing.T, host string, port int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		c, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 50*time.Millisecond)
		if err == nil {
			c.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("listen timeout:", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestWebDebugRestartEndpoint(t *testing.T) {
	publicLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	publicPort := publicLn.Addr().(*net.TCPAddr).Port
	publicLn.Close()

	innerLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer innerLn.Close()
	innerPort := innerLn.Addr().(*net.TCPAddr).Port
	innerSrv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("[]"))
	})}
	go innerSrv.Serve(innerLn)
	defer innerSrv.Close()

	restarted := make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go serveWebDebugProxy(ctx, publicPort, innerPort, func() {
		select {
		case restarted <- struct{}{}:
		default:
		}
		cancel()
	})
	waitTCP(t, "127.0.0.1", publicPort)

	req, err := http.NewRequest(http.MethodPost, "http://127.0.0.1:"+strconv.Itoa(publicPort)+webDebugRestartPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body["ok"] != true {
		t.Fatalf("body = %#v", body)
	}

	select {
	case <-restarted:
	case <-time.After(2 * time.Second):
		t.Fatal("onRestart was not called")
	}
}

func TestWebDebugRestartRejectsGet(t *testing.T) {
	publicLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	publicPort := publicLn.Addr().(*net.TCPAddr).Port
	publicLn.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go serveWebDebugProxy(ctx, publicPort, 1, func() {})
	waitTCP(t, "127.0.0.1", publicPort)

	resp, err := http.Get("http://127.0.0.1:" + strconv.Itoa(publicPort) + webDebugRestartPath)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", resp.StatusCode)
	}
}

func TestWebDebugBridgeAcquireForceClosesStuck(t *testing.T) {
	var sessionMu sync.Mutex
	bridge := &webDebugBridge{sessionMu: &sessionMu}
	sessionMu.Lock()

	clientLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer clientLn.Close()
	upLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer upLn.Close()

	clientConn, err := net.Dial("tcp", clientLn.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer clientConn.Close()
	upConn, err := net.Dial("tcp", upLn.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer upConn.Close()
	bridge.setConns(upConn, clientConn)

	unlocked := make(chan struct{})
	go func() {
		// Simulate the stuck holder: wait until forceClose kills a conn, then unlock.
		buf := make([]byte, 1)
		_, _ = upConn.Read(buf)
		sessionMu.Unlock()
		close(unlocked)
	}()

	if !bridge.acquire(2 * time.Second) {
		t.Fatal("bridge.acquire should force-close and take the lock")
	}
	bridge.sessionMu.Unlock()
	select {
	case <-unlocked:
	case <-time.After(2 * time.Second):
		t.Fatal("stuck holder did not unlock")
	}
}

func TestWebDebugPreferredPortEnv(t *testing.T) {
	t.Setenv(webDebugPortEnv, "19334")
	if p := webDebugPreferredPort(); p != 19334 {
		t.Fatalf("preferred = %d", p)
	}
	t.Setenv(webDebugPortEnv, "")
	if p := webDebugPreferredPort(); p != webDebugDefaultPort {
		t.Fatalf("preferred = %d", p)
	}
}

func TestErrWebDebugRestartDistinct(t *testing.T) {
	if errors.Is(errWebDebugRestart, context.Canceled) {
		t.Fatal("restart sentinel must not look like context.Canceled")
	}
}
