package mcp

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DIYgod/pinky/internal/demo"
	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/gateway"
	"github.com/DIYgod/pinky/internal/policy"
)

type personProv struct{ dev *demo.Device }

func (p *personProv) Platform() driver.Platform { return p.dev.Info().Platform }

func (p *personProv) List(context.Context) ([]driver.Info, error) {
	return []driver.Info{p.dev.Info()}, nil
}

func (p *personProv) Open(_ context.Context, id string) (driver.Device, error) {
	if p.dev.Info().ID != id {
		return nil, driver.ErrNotFound
	}
	return p.dev, nil
}

func newPersonServer(t *testing.T) (string, *demo.Device, *gateway.Gateway) {
	t.Helper()
	dev := demo.NewDevice("pixel", "Pixel", driver.Android)
	g, err := gateway.New(gateway.Options{
		Providers:      []driver.Provider{&personProv{dev: dev}},
		Policy:         policy.Default(),
		TrustNewAgents: true,
		DataDir:        t.TempDir(),
		NoScreenshots:  true,
		SettleMax:      200 * time.Millisecond,
		PollInterval:   5 * time.Millisecond,
		MaxBlock:       2 * time.Second,
		DiscoverEvery:  20 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { g.Close() })
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && len(g.Devices()) != 1 {
		time.Sleep(10 * time.Millisecond)
	}
	if len(g.Devices()) != 1 {
		t.Fatal("the phone did not come online")
	}
	ts := httptest.NewServer(New(g, "test").HTTP("secret-token"))
	t.Cleanup(ts.Close)
	return ts.URL, dev, g
}

func postPerson(t *testing.T, base, token, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, base+PersonPath, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func statusOf(g *gateway.Gateway, id string) gateway.DeviceStatus {
	for _, d := range g.Devices() {
		if d.Info.ID == id {
			return d.Status
		}
	}
	return ""
}

func TestHTTPPersonNeedsToken(t *testing.T) {
	base, dev, _ := newPersonServer(t)
	for _, tok := range []string{"", "nope"} {
		if code, _ := postPerson(t, base, tok, `{"device":"pixel","action":"text","text":"hi"}`); code != http.StatusUnauthorized {
			t.Fatalf("token %q: status %d", tok, code)
		}
	}
	for _, in := range dev.Inputs() {
		if in.Kind == "type" {
			t.Fatal("typed without the token")
		}
	}
}

func TestHTTPPersonTypesAndPressesKeys(t *testing.T) {
	base, dev, _ := newPersonServer(t)
	if code, body := postPerson(t, base, "secret-token", `{"device":"pixel","action":"text","text":"hello"}`); code != http.StatusNoContent {
		t.Fatalf("text: %d %s", code, body)
	}
	if code, body := postPerson(t, base, "secret-token", `{"device":"pixel","action":"key","key":"enter"}`); code != http.StatusNoContent {
		t.Fatalf("key: %d %s", code, body)
	}
	var typed, entered bool
	for _, in := range dev.Inputs() {
		if in.Kind == "type" && in.Text == "hello" {
			typed = true
		}
		if in.Kind == "key" && in.Text == "enter" {
			entered = true
		}
	}
	if !typed || !entered {
		t.Fatalf("typed %v entered %v: %+v", typed, entered, dev.Inputs())
	}
}

func TestHTTPPersonTakeOverAndHandBack(t *testing.T) {
	base, _, g := newPersonServer(t)
	if code, body := postPerson(t, base, "secret-token", `{"device":"pixel","action":"takeover"}`); code != http.StatusNoContent {
		t.Fatalf("takeover: %d %s", code, body)
	}
	if st := statusOf(g, "pixel"); st != gateway.DeviceInControl {
		t.Fatalf("after takeover the phone is %s", st)
	}
	if code, body := postPerson(t, base, "secret-token", `{"device":"pixel","action":"handback"}`); code != http.StatusNoContent {
		t.Fatalf("handback: %d %s", code, body)
	}
	if st := statusOf(g, "pixel"); st == gateway.DeviceInControl {
		t.Fatal("still in control after hand back")
	}
}

func TestHTTPPersonRejectsBadRequests(t *testing.T) {
	base, _, _ := newPersonServer(t)
	for _, body := range []string{
		`{"device":"pixel","action":"reboot"}`,
		`{"device":"","action":"handback"}`,
		`{"device":"pixel","action":"key","key":"power"}`,
		`{"device":"pixel","action":"text"}`,
		`not json`,
	} {
		if code, msg := postPerson(t, base, "secret-token", body); code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", body, code, msg)
		}
	}
	big := `{"device":"pixel","action":"text","text":"` + strings.Repeat("a", maxPersonBody+10) + `"}`
	if code, _ := postPerson(t, base, "secret-token", big); code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized body: %d", code)
	}
}

func TestHTTPPersonUnknownDeviceIsNot404(t *testing.T) {
	base, _, _ := newPersonServer(t)
	code, msg := postPerson(t, base, "secret-token", `{"device":"remote:pixel","action":"handback"}`)
	if code != http.StatusUnprocessableEntity || !strings.Contains(msg, "unknown device") {
		t.Fatalf("unknown device: %d %s", code, msg)
	}
}
