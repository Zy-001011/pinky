package ios

import (
	"net"
	"os"
	"testing"

	goios "github.com/danielpaulus/go-ios/ios"
)

func goiosDeviceZero() goios.DeviceEntry {
	return goios.DeviceEntry{}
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
	ln, err := net.Listen("tcp", "127.0.0.1:9222")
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
