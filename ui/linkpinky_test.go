package ui

import (
	"context"
	"net/http"
	"strings"
	"testing"

	mg "github.com/egoist/mygo/ui"

	"github.com/DIYgod/pinky/cmd/pinky/locales"
	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/gateway"
	"github.com/DIYgod/pinky/internal/remotepinky"
	"github.com/DIYgod/pinky/internal/secret"
	"github.com/DIYgod/pinky/ui/fakeapi"
)

func TestListenRemoteAddr(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"127.0.0.1:7465", "0.0.0.0:7465"},
		{"localhost:7465", "0.0.0.0:7465"},
		{"[::1]:7465", "0.0.0.0:7465"},
		{"0.0.0.0:7465", "0.0.0.0:7465"},
		{"192.168.1.10:7465", "192.168.1.10:7465"},
		{":7465", ":7465"},
	} {
		if got := ListenRemoteAddr(c.in); got != c.want {
			t.Errorf("ListenRemoteAddr(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestReachableRemoteURL(t *testing.T) {
	defer func() { lanIPv4 = firstLANIPv4 }()
	lanIPv4 = func() string { return "192.168.1.20" }
	if got := ReachableRemoteURL("0.0.0.0:7465"); got != "http://192.168.1.20:7465/mcp" {
		t.Errorf("unspecified = %q", got)
	}
	if got := ReachableRemoteURL("127.0.0.1:7465"); got != "http://127.0.0.1:7465/mcp" {
		t.Errorf("loopback = %q", got)
	}
}

func TestRemoteAllowOthers(t *testing.T) {
	ta := newTestApp(t, fakeapi.OnePhone)
	ta.opt.AgentToken = "tok-5ecret"
	defer func() { lanIPv4 = firstLANIPv4 }()
	lanIPv4 = func() string { return "192.168.1.20" }
	ta.sync()
	ta.page, ta.set.sec = pageSettings, secAgents
	tt := mg.NewTester(ta.view, 1280, 1600)
	if err := tt.Click(locales.RemoteToggle()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if hasText(tt, locales.RemoteAllowOthers()) == false || hasText(tt, locales.RemoteOthersWarning()) {
		t.Errorf("allow others missing, or warning too early: %q", tt.Texts())
	}
	if err := tt.Click(locales.RemoteAllowOthers()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !ta.settings.RemoteAllowOthers {
		t.Fatal("the switch did not turn allow others on")
	}
	if !hasText(tt, locales.RemoteOthersWarning()) || !hasText(tt, "http://192.168.1.20:7465/mcp") {
		t.Errorf("warning or LAN URL missing: %q", tt.Texts())
	}
	if !hasText(tt, locales.LinkPinkyTitle()) || !hasText(tt, locales.LinkPinkyToggle()) {
		t.Errorf("the other-computer section is missing: %q", tt.Texts())
	}
}

func TestLinkPinkyConnectsAndListsPhones(t *testing.T) {
	ta := newTestApp(t, fakeapi.OnePhone)
	store := &secret.Memory{}
	ta.opt.Secrets = store
	listed := 0
	listRemotePhones = func(_ context.Context, mcpURL, token string, _ *http.Client) ([]remotepinky.Phone, error) {
		listed++
		if mcpURL != "http://192.168.1.10:7465/mcp" || token != "tok-from-mac" {
			t.Errorf("List(%q, %q)", mcpURL, token)
		}
		return []remotepinky.Phone{{
			ID: "iphone-13", Name: "iPhone 13", Platform: driver.IOS,
			State: driver.StateOnline, OSVersion: "16.5", Status: gateway.DeviceIdle,
			StatusLine: "Idle",
		}}, nil
	}
	t.Cleanup(func() { listRemotePhones = remotepinky.List })

	ta.sync()
	ta.page, ta.set.sec = pageSettings, secAgents
	tt := mg.NewTester(ta.view, 1280, 1600)
	tt.Frame()
	if err := tt.Click(locales.LinkPinkyToggle()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !ta.settings.RemotePinky {
		t.Fatal("the switch did not turn on")
	}
	ta.link.editingURL, ta.link.url = true, "http://192.168.1.10:7465/mcp"
	tt.Frame()
	if err := tt.Click(locales.SettingsSave()); err != nil {
		t.Fatal(err)
	}
	if ta.settings.RemotePinkyURL != "http://192.168.1.10:7465/mcp" {
		t.Fatalf("URL %q", ta.settings.RemotePinkyURL)
	}
	ta.link.token = "tok-from-mac"
	tt.Frame()
	if err := tt.Click(locales.LinkPinkyConnect()); err != nil {
		t.Fatal(err)
	}
	got, err := secret.Get(context.Background(), store, secret.RemotePinkyTokenAccount)
	if err != nil || got != "tok-from-mac" {
		t.Fatalf("token in the store: %q, %v", got, err)
	}
	ta.waitFor(t, "the other computer's phones", func() bool {
		tt.Frame()
		return ta.link.ok && len(ta.link.phones) == 1
	})
	if listed == 0 || !hasText(tt, locales.LinkPinkyConnected()) || !hasText(tt, "iPhone 13") {
		t.Errorf("listed %d, texts %q", listed, tt.Texts())
	}
	id := remotepinky.EncodeID("iphone-13")
	if d := ta.device(id); d == nil || d.Info.Name != "iPhone 13" {
		t.Fatalf("sidebar is missing the remote phone: %+v", ta.devices)
	}
	ta.selectPhone(id)
	ta.page = pagePhones
	tt = mg.NewTester(ta.view, 1280, 820)
	tt.Frame()
	if !hasText(tt, locales.LinkPinkyOnOther()) || !hasText(tt, locales.LinkPinkyWatchHere()) || !hasText(tt, locales.PhoneScreenLabel("iPhone 13")) {
		t.Errorf("the remote phone page: %q", tt.Texts())
	}
	if strings.Contains(strings.Join(tt.Texts(), "\n"), locales.LinkPinkyOnOther()) && connectionLine(*ta.device(id)) != "iPhone · "+locales.LinkPinkyOnOther() {
		t.Errorf("connection line %q", connectionLine(*ta.device(id)))
	}

	// Turning the switch off drops the remote phones, not this computer's.
	ta.page, ta.set.sec = pageSettings, secAgents
	tt = mg.NewTester(ta.view, 1280, 1600)
	tt.Frame()
	if err := tt.Click(locales.LinkPinkyToggle()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if ta.settings.RemotePinky || ta.device(id) != nil {
		t.Fatalf("still on or still listing the remote phone: on %v devices %+v", ta.settings.RemotePinky, ta.devices)
	}
}

func TestLinkPinkyOffByDefault(t *testing.T) {
	s := DefaultSettings()
	if s.RemoteAgents || s.RemoteAllowOthers || s.RemotePinky || s.RemotePinkyURL != "" {
		t.Fatalf("defaults %+v", s)
	}
}

// TestLinkPinkySaveWhenSecretsUnset is the running app's case: Options.Secrets
// is left nil and the token goes to the system keychain, not into Settings.
func TestLinkPinkySaveWhenSecretsUnset(t *testing.T) {
	ta := newTestApp(t, fakeapi.OnePhone)
	store := &secret.Memory{}
	systemStore = func() secret.Store { return store }
	t.Cleanup(func() { systemStore = secret.System })
	ta.opt.Secrets = nil

	ta.sync()
	ta.page, ta.set.sec = pageSettings, secAgents
	tt := mg.NewTester(ta.view, 1280, 1600)
	tt.Frame()
	if err := tt.Click(locales.LinkPinkyToggle()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	ta.link.editingURL, ta.link.url = true, "http://172.16.10.6:7465/mcp"
	tt.Frame()
	if err := tt.Click(locales.SettingsSave()); err != nil {
		t.Fatal(err)
	}
	ta.link.token = "tok-from-mac"
	tt.Frame()
	if err := tt.Click(locales.LinkPinkyConnect()); err != nil {
		t.Fatal(err)
	}
	if ta.link.err == locales.LinkPinkyNoSecrets() {
		t.Fatal("treated a nil Options.Secrets as no keychain")
	}
	if ta.link.err != "" {
		t.Fatalf("connect: %s", ta.link.err)
	}
	got, err := secret.Get(context.Background(), store, secret.RemotePinkyTokenAccount)
	if err != nil || got != "tok-from-mac" {
		t.Fatalf("token in the system store: %q, %v", got, err)
	}
}

// TestLinkPinkySaveNeedsAKeychain says so only when the store cannot keep
// secrets, not when Options.Secrets is merely unset.
func TestLinkPinkySaveNeedsAKeychain(t *testing.T) {
	ta := newTestApp(t, fakeapi.OnePhone)
	ta.opt.Secrets = unsupportedStore{}
	ta.settings.RemotePinky = true
	ta.settings.RemotePinkyURL = "http://172.16.10.6:7465/mcp"
	ta.link.token = "tok-from-mac"
	ta.page, ta.set.sec = pageSettings, secAgents
	tt := mg.NewTester(ta.view, 1280, 1600)
	tt.Frame()
	if err := tt.Click(locales.LinkPinkyConnect()); err != nil {
		t.Fatal(err)
	}
	if ta.link.err != locales.LinkPinkyNoSecrets() {
		t.Fatalf("err %q, want %q", ta.link.err, locales.LinkPinkyNoSecrets())
	}
}
