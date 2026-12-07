package ios

import (
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	goios "github.com/danielpaulus/go-ios/ios"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strconv"
	"time"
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
	go func() { errCh <- serveWebDebugProxy(ctx, publicPort, innerPort) }()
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

