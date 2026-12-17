package gateway

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/DIYgod/pinky/internal/demo"
	"github.com/DIYgod/pinky/internal/driver"
)

// flipProvider lists a demo iPhone over usb, wifi, or not at all. The
// official demo provider still lists a phone after SetOffline, which is
// the listed-but-offline path, not the usbmux "gone from List" path.
type flipProvider struct {
	*demo.Provider
	mu     sync.Mutex
	listed bool
	conn   string
}

func (p *flipProvider) set(listed bool, conn string) {
	p.mu.Lock()
	p.listed = listed
	if conn != "" {
		p.conn = conn
	}
	p.mu.Unlock()
}

func (p *flipProvider) List(ctx context.Context) ([]driver.Info, error) {
	infos, err := p.Provider.List(ctx)
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.listed {
		return nil, err
	}
	for i := range infos {
		infos[i].Connection = p.conn
	}
	return infos, err
}

func (p *flipProvider) SetWiFi(bool)        {}
func (p *flipProvider) UseOverWiFi(string) {}

func newFlipGateway(t *testing.T) (*Gateway, *flipProvider) {
	t.Helper()
	dev := demo.NewDevice("iphone", "iPhone", driver.IOS)
	p := &flipProvider{Provider: demo.NewProvider(driver.IOS, dev), listed: true, conn: "usb"}
	g, _ := newTestGateway(t, func(o *Options) { o.Providers = []driver.Provider{p} })
	return g, p
}

func withUSBGoneGrace(t *testing.T, d time.Duration) {
	t.Helper()
	// Other tests in this package keep the production grace at 0 (init in
	// shared_test.go) so unplug tests still go offline on the next pass.
	t.Cleanup(func() { usbGoneGrace = 0 })
	usbGoneGrace = d
}

// TestUSBUnlistedGrace: an open phone that vanishes from a successful List
// stays online for a few seconds, then goes offline if it does not return.
func TestUSBUnlistedGrace(t *testing.T) {
	withUSBGoneGrace(t, 80*time.Millisecond)
	g, p := newFlipGateway(t)
	waitFor(t, "the iPhone online", func() bool {
		v, ok := viewOf(g, "iphone")
		return ok && v.Status == DeviceIdle
	})

	p.set(false, "")
	g.Refresh(context.Background())
	v, ok := viewOf(g, "iphone")
	if !ok || v.Status == DeviceOffline {
		t.Fatalf("during the grace: %+v, listed %v; want it still online", v, ok)
	}

	waitFor(t, "offline after the grace", func() bool {
		v, ok := viewOf(g, "iphone")
		return ok && v.Status == DeviceOffline
	})
}

// TestUSBUnlistedGraceRecovers: a brief dropout that comes back within the
// grace never marks the phone offline.
func TestUSBUnlistedGraceRecovers(t *testing.T) {
	withUSBGoneGrace(t, 80*time.Millisecond)
	g, p := newFlipGateway(t)
	waitFor(t, "the iPhone online", func() bool {
		v, ok := viewOf(g, "iphone")
		return ok && v.Status == DeviceIdle
	})

	p.set(false, "")
	g.Refresh(context.Background())
	p.set(true, "usb")
	g.Refresh(context.Background())
	v, ok := viewOf(g, "iphone")
	if !ok || v.Status == DeviceOffline {
		t.Fatalf("after it came back within the grace: %+v, listed %v", v, ok)
	}
	// A later pass must not still be counting the brief absence.
	time.Sleep(100 * time.Millisecond)
	g.Refresh(context.Background())
	v, ok = viewOf(g, "iphone")
	if !ok || v.Status == DeviceOffline {
		t.Fatalf("after the grace window, still listed: %+v, listed %v", v, ok)
	}
}

// TestUSBGoneStaysOnWiFi: when USB disappears but the same phone is still
// listed over the network, the session moves to Wi-Fi and stays reachable.
// This is the path "Use iPhones and iPads over Wi-Fi" already has; the iOS
// provider can also expose the same listing as a USB-loss fallback without
// turning that setting on (see TestUSBDropoutFallsBackToNetworkWithoutWiFiSetting).
func TestUSBGoneStaysOnWiFi(t *testing.T) {
	// Grace is not what keeps it online: the next List already has it.
	g, p := newFlipGateway(t)
	waitFor(t, "the iPhone online on the cable", func() bool {
		v, ok := viewOf(g, "iphone")
		return ok && v.Status == DeviceIdle && v.Info.Connection == "usb"
	})

	p.set(true, "wifi")
	waitFor(t, "online on Wi-Fi", func() bool {
		v, _ := viewOf(g, "iphone")
		return v.Info.Connection == "wifi" && v.Status != DeviceOffline
	})
}

// TestUSBDisconnectWaitsForWiFiEvenWithWhy: setOffline with why "the phone
// disconnected" (the unlisted-past-grace path) must still arm dropWait when
// Wi-Fi is on, so agents wait for a Network listing instead of failing at once.
func TestUSBDisconnectWaitsForWiFiEvenWithWhy(t *testing.T) {
	g, _ := newFlipGateway(t)
	g.SetWiFi(true)
	waitFor(t, "the iPhone online", func() bool {
		v, ok := viewOf(g, "iphone")
		return ok && v.Status == DeviceIdle && v.Info.Connection == "usb"
	})
	g.mu.Lock()
	d := g.devices["iphone"]
	if d == nil {
		g.mu.Unlock()
		t.Fatal("no iphone device")
	}
	g.known[d.id] = true
	d.over = "usb"
	g.mu.Unlock()

	g.setOffline(d, "the phone disconnected")

	g.mu.Lock()
	defer g.mu.Unlock()
	if d.online || d.dev != nil {
		t.Fatalf("still online after setOffline: online=%v dev=%v", d.online, d.dev != nil)
	}
	if time.Now().After(d.moving) {
		t.Fatalf("dropWait not armed: moving=%v (want in the future)", d.moving)
	}
	if d.offlineWhy != "the phone disconnected" {
		t.Fatalf("offlineWhy=%q", d.offlineWhy)
	}
}
