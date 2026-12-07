package ios

import (
	"net"
	"net/http"
	"os"
	"strings"
	"testing"

	goios "github.com/danielpaulus/go-ios/ios"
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
	req := &http.Request{Host: "192.168.1.20:9222"}
	if got := advertiseHostPort(req, 9222); got != "192.168.1.20:9222" {
		t.Fatalf("got %q", got)
	}
	req = &http.Request{Host: "127.0.0.1:9222"}
	if got := advertiseHostPort(req, 9222); got != "127.0.0.1:9222" {
		t.Fatalf("got %q", got)
	}
	req = &http.Request{Host: "0.0.0.0:9222"}
	if got := advertiseHostPort(req, 9222); got != "127.0.0.1:9222" {
		t.Fatalf("0.0.0.0 advertise = %q, want loopback", got)
	}
	req = &http.Request{Host: "mac.local"}
	if got := advertiseHostPort(req, 9222); got != "mac.local:9222" {
		t.Fatalf("host without port = %q", got)
	}
	if got := advertiseHostPort(nil, 9222); got != "127.0.0.1:9222" {
		t.Fatalf("nil request = %q", got)
	}
}

func TestRewriteCDPAdvertiseURLs(t *testing.T) {
	in := []byte(`[{"webSocketDebuggerUrl":"ws://127.0.0.1:19222/devtools/page/abc","devtoolsFrontendUrl":"/devtools/inspector.html?ws=127.0.0.1:19222/devtools/page/abc"}]`)
	out := rewriteCDPAdvertiseURLs(in, "127.0.0.1:19222", "192.168.1.8:9222")
	s := string(out)
	if strings.Contains(s, "127.0.0.1:19222") {
		t.Fatalf("inner left in %s", s)
	}
	if !strings.Contains(s, "ws://192.168.1.8:9222/devtools/page/abc") {
		t.Fatalf("missing rewritten ws url in %s", s)
	}
	broken := []byte(`{"webSocketDebuggerUrl":"ws://0.0.0.0:9222/devtools/page/x"}`)
	fixed := string(rewriteCDPAdvertiseURLs(broken, "127.0.0.1:1", "10.0.0.2:9222"))
	if strings.Contains(fixed, "ws://0.0.0.0:") {
		t.Fatalf("0.0.0.0 not rewritten: %s", fixed)
	}
	if !strings.Contains(fixed, "ws://10.0.0.2:9222/") {
		t.Fatalf("want LAN host in %s", fixed)
	}
}
