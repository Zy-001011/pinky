package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mg "github.com/egoist/mygo/ui"

	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/gateway"
	"github.com/DIYgod/pinky/internal/secret"
	"github.com/DIYgod/pinky/ui/fakeapi"
)

func openPixelLogs(t *testing.T, ta *testApp) *mg.Tester {
	t.Helper()
	ta.sel = "pixel-9"
	tt := mg.NewTester(ta.view, 1280, 1020)
	if err := tt.Click("Logs"); err != nil {
		t.Fatalf("no Logs tab: %v: %q", err, tt.Texts())
	}
	ta.waitFor(t, "the default app log", func() bool {
		return ta.logs.appID == "com.dinely.app" && !ta.logs.loading && len(ta.logs.lines) >= 3
	})
	return tt
}

func TestAndroidLogsShowInTheTasksPane(t *testing.T) {
	ta := newTestApp(t, fakeapi.OnePhone)
	ta.sync()
	tt := openPixelLogs(t, ta)
	tt.Frame()
	if hasText(tt, "s3cret-value") {
		t.Fatalf("the password is on screen: %q", tt.Texts())
	}
	mustHave(t, tt, "Logs", "phone is ready", "[redacted]")
	if ta.devices[0].Info.Platform != driver.Android {
		t.Fatalf("this test needs the Android phone, got %s", ta.devices[0].Info.Platform)
	}
}

func TestLogViewHideThenShowKeepsLines(t *testing.T) {
	ta := newTestApp(t, fakeapi.OnePhone)
	ta.sync()
	ta.sel = "pixel-9"
	tt := mg.NewTester(ta.view, 1280, 820)
	if err := tt.Click("Logs"); err != nil {
		t.Fatal(err)
	}
	ta.waitFor(t, "the first lines", func() bool { return ta.logs.appID == "com.dinely.app" && !ta.logs.loading && len(ta.logs.lines) >= 3 })
	if ta.api.LogStopCount("pixel-9") != 0 {
		t.Fatal("opening logs stopped the follow")
	}
	if err := tt.Click("Tasks"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !ta.logs.enabled || ta.logs.show {
		t.Fatalf("hiding the view stopped collecting or left the log pane up: enabled=%v show=%v", ta.logs.enabled, ta.logs.show)
	}
	if hasText(tt, "phone is ready") {
		t.Fatalf("the log stayed on the Tasks tab: %q", tt.Texts())
	}
	if err := ta.api.AppendRuntimeLog("pixel-9", driver.LogLine{
		Time: time.Unix(1_700_000_002, 0), PID: 300, Level: driver.LevelInfo, Tag: "Pinky", Text: "arrived while hidden",
	}); err != nil {
		t.Fatal(err)
	}
	ta.fetchLogs()
	ta.waitFor(t, "the hidden line", func() bool { return !ta.logs.loading && hasLogText(ta.logs.lines, "arrived while hidden") })
	if ta.api.LogStopCount("pixel-9") != 0 {
		t.Fatalf("switching to Tasks stopped the follow: %d", ta.api.LogStopCount("pixel-9"))
	}
	if err := tt.Click("Logs"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	mustHave(t, tt, "phone is ready", "[redacted]", "arrived while hidden")
	if ta.api.LogStopCount("pixel-9") != 0 {
		t.Fatalf("showing the view again restarted the follow by stopping it: %d", ta.api.LogStopCount("pixel-9"))
	}
}

func TestCopyUsesTheFilteredFullBuffer(t *testing.T) {
	ta := newTestApp(t, fakeapi.OnePhone)
	ta.sync()
	ta.sel = "pixel-9"
	for i := 0; i < 80; i++ {
		if err := ta.api.AppendRuntimeLog("pixel-9", driver.LogLine{
			Time: time.Unix(1_700_000_100+int64(i), 0), PID: 400 + i, Level: driver.LevelInfo,
			Tag: "Noise", Text: "scroll line",
		}); err != nil {
			t.Fatal(err)
		}
	}
	tt := mg.NewTester(ta.view, 1280, 820)
	if err := tt.Click("Logs"); err != nil {
		t.Fatal(err)
	}
	ta.waitFor(t, "the long log", func() bool { return !ta.logs.loading && len(ta.logs.lines) > 80 })
	tt.Frame()
	if err := tt.Click("Filter"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Errors"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if hasText(tt, "phone is ready") || hasText(tt, "scroll line") {
		t.Fatalf("the filter left other lines on screen: %q", tt.Texts())
	}
	if !hasText(tt, "[redacted]") {
		t.Fatalf("the error line is gone: %q", tt.Texts())
	}
	shown := ta.logs.shown()
	if len(shown) != 1 {
		t.Fatalf("filtered buffer %d lines: %+v", len(shown), shown)
	}
	if err := tt.Click("Copy"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	got := tt.Clipboard()
	want := formatLogLines(shown)
	if got != want {
		t.Fatalf("copied %q, want %q", got, want)
	}
	if strings.Contains(got, "s3cret-value") || strings.Contains(got, "phone is ready") || strings.Contains(got, "scroll line") {
		t.Fatalf("copy included hidden lines: %q", got)
	}
	if !strings.Contains(got, "[redacted]") {
		t.Fatalf("copy missed the filtered line: %q", got)
	}
}

func TestRuntimeLogsFilterAndSave(t *testing.T) {
	ta := newTestApp(t, fakeapi.OnePhone)
	ta.sync()
	ta.sel = "pixel-9"
	tt := mg.NewTester(ta.view, 1280, 820)
	if err := tt.Click("More phone controls"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("App logs"); err != nil {
		t.Fatalf("no app logs: %v: %q", err, tt.Texts())
	}
	ta.waitFor(t, "the log lines", func() bool { return ta.logs.appID == "com.dinely.app" && !ta.logs.loading && ta.logs.show && len(ta.logs.lines) >= 3 })
	tt.Frame()
	if hasText(tt, "s3cret-value") {
		t.Fatalf("the password is on screen: %q", tt.Texts())
	}
	mustHave(t, tt, "Logs", "phone is ready", "[redacted]")
	if err := tt.Click("Filter"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Errors"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if hasText(tt, "phone is ready") {
		t.Fatalf("info line stayed: %q", tt.Texts())
	}
	if !hasText(tt, "[redacted]") {
		t.Fatalf("error line gone: %q", tt.Texts())
	}
	// The pane copies the filtered buffer; keep a file save as well so a
	// regression still has a path to write the same lines.
	dir, err := ta.exportTo()
	if err != nil {
		t.Fatal(err)
	}
	a := ta
	a.saveLogs(a.logs.shown())
	a.waitFor(t, "the saved file", func() bool {
		entries, err := os.ReadDir(dir)
		return err == nil && len(entries) == 1
	})
	entries, _ := os.ReadDir(dir)
	data, err := os.ReadFile(filepath.Join(dir, entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "s3cret-value") || !strings.Contains(string(data), "[redacted]") {
		t.Fatalf("saved file %q", data)
	}
	if strings.Contains(string(data), "phone is ready") {
		t.Fatal("the save included a line the filter hid")
	}
}

func TestAutoUnlockStaysOffUntilAsked(t *testing.T) {
	ta := newTestApp(t, fakeapi.Locked)
	store := ta.opt.Secrets.(*secret.Memory)
	if err := store.Save(secret.PINAccount("pixel-9"), "2468"); err != nil {
		t.Fatal(err)
	}
	ta.waitFor(t, "the keychain", func() bool { return ta.pin.ready && ta.pin.saved["pixel-9"] })
	if ta.settings.AutoUnlock || ta.settings.AutoEnterPassword {
		t.Fatal("automatic unlock is on by default")
	}
	if ta.devices[0].Status != gateway.DeviceLocked && len(ta.needs) == 0 {
		t.Fatal("the phone unlocked with the switches off")
	}
	if ta.api.ReachCount("pixel-9") != 0 || ta.api.UnlockCount("pixel-9") != 0 {
		t.Fatalf("Unlock %d ReachLock %d", ta.api.UnlockCount("pixel-9"), ta.api.ReachCount("pixel-9"))
	}
}

func TestLockDoesNotUnlockOrPrompt(t *testing.T) {
	ta := newTestApp(t, fakeapi.OnePhone)
	store := ta.opt.Secrets.(*secret.Memory)
	var confirms int
	store.Confirm = func(string) error { confirms++; return nil }
	if err := store.Save(secret.PINAccount("pixel-9"), "2468"); err != nil {
		t.Fatal(err)
	}
	ta.waitFor(t, "the keychain", func() bool { return ta.pin.ready && ta.pin.saved["pixel-9"] })
	ta.settings.UnlockFromComputer = true
	ta.settings.AutoUnlock = true
	ta.settings.AutoEnterPassword = true
	if err := ta.api.SetLocked("pixel-9", true); err != nil {
		t.Fatal(err)
	}
	ta.sync()
	ta.considerAutoUnlock()
	ta.waitFor(t, "the lock", func() bool {
		d := ta.device("pixel-9")
		return d != nil && d.Status == gateway.DeviceLocked
	})
	if ta.api.UnlockCount("pixel-9") != 0 || ta.api.ReachCount("pixel-9") != 0 || confirms != 0 {
		t.Fatalf("lock triggered Unlock %d ReachLock %d confirm %d", ta.api.UnlockCount("pixel-9"), ta.api.ReachCount("pixel-9"), confirms)
	}
	if pin, err := store.Reveal(t.Context(), secret.PINAccount("pixel-9"), "test"); err != nil || pin != "2468" {
		t.Fatalf("keychain %q %v", pin, err)
	}
}

func TestScreenOffDoesNotUnlockOrPrompt(t *testing.T) {
	ta := newTestApp(t, fakeapi.Companion)
	store := ta.opt.Secrets.(*secret.Memory)
	var confirms int
	store.Confirm = func(string) error { confirms++; return nil }
	ta.waitFor(t, "the phone", func() bool { return len(ta.devices) > 0 && ta.devices[0].Status == gateway.DeviceIdle })
	id := ta.devices[0].Info.ID
	if err := store.Save(secret.PINAccount(id), "2468"); err != nil {
		t.Fatal(err)
	}
	ta.waitFor(t, "the keychain", func() bool { return ta.pin.ready && ta.pin.saved[id] })
	ta.settings.UnlockFromComputer = true
	ta.settings.AutoUnlock = true
	ta.settings.AutoEnterPassword = true
	if err := ta.api.SetScreenOff(id, true); err != nil {
		t.Fatal(err)
	}
	ta.sync()
	ta.considerAutoUnlock()
	ta.waitFor(t, "the screen to be off", func() bool {
		d := ta.device(id)
		return d != nil && d.ScreenOff
	})
	if ta.api.UnlockCount(id) != 0 || ta.api.ReachCount(id) != 0 || confirms != 0 {
		t.Fatalf("screen-off triggered Unlock %d ReachLock %d confirm %d", ta.api.UnlockCount(id), ta.api.ReachCount(id), confirms)
	}
	d := ta.device(id)
	if d == nil || !d.ScreenOff {
		t.Fatal("the screen was turned back on")
	}
}

func TestPhoneAutoUnlockOverridesSafety(t *testing.T) {
	s := DefaultSettings()
	if s.AutoUnlock || s.AutoEnterPassword || s.autoUnlockOn("pixel") {
		t.Fatal("defaults are on")
	}
	s.UnlockFromComputer = true
	s.AutoUnlock = true
	s.AutoEnterPassword = true
	if !s.autoUnlockOn("pixel") || !s.phoneAutoEnter("pixel") {
		t.Fatal("a phone did not follow Safety")
	}
	s.setPhoneAutoUnlock("pixel", false)
	if s.autoUnlockOn("pixel") || !s.AutoUnlock {
		t.Fatal("the phone's switch did not override Safety")
	}
	cloned := s.clone()
	cloned.setPhoneAutoEnter("pixel", false)
	if !s.phoneAutoEnter("pixel") {
		t.Fatal("changing the copy changed the original")
	}
	s.clearPhoneAutoUnlock("pixel")
	if !s.autoUnlockOn("pixel") {
		t.Fatal("clearing the phone's choice did not follow Safety")
	}
}

func hasLogText(lines []driver.LogLine, text string) bool {
	for _, l := range lines {
		if strings.Contains(l.Text, text) {
			return true
		}
	}
	return false
}

func TestLogsShowOnlyTheSelectedApp(t *testing.T) {
	ta := newTestApp(t, fakeapi.OnePhone)
	ta.sync()
	tt := openPixelLogs(t, ta)
	tt.Frame()
	if hasText(tt, "message from the other app") {
		t.Fatalf("the other app's line is on screen: %q", tt.Texts())
	}
	mustHave(t, tt, "phone is ready")
	ta.selectLogApp("com.chatter.app", "Chatter", 0, false)
	ta.fetchLogs()
	ta.waitFor(t, "Chatter's log", func() bool {
		return ta.logs.appID == "com.chatter.app" && !ta.logs.loading && hasLogText(ta.logs.lines, "message from the other app")
	})
	tt.Frame()
	mustHave(t, tt, "message from the other app")
	if hasText(tt, "phone is ready") || hasText(tt, "cart ready") {
		t.Fatalf("Dinely's lines stayed after switching app: %q", tt.Texts())
	}
}

func TestLogsDefaultToNative(t *testing.T) {
	ta := newTestApp(t, fakeapi.OnePhone)
	ta.sync()
	tt := openPixelLogs(t, ta)
	tt.Frame()
	if ta.logs.source.Normalize() != driver.LogSourceNative {
		t.Fatalf("source %q, want native", ta.logs.source)
	}
	mustHave(t, tt, "Native", "phone is ready", "[redacted]")
	if hasText(tt, "cart ready") {
		t.Fatalf("a frontend line is on screen while native is selected: %q", tt.Texts())
	}
	shown := ta.logs.shown()
	for _, l := range shown {
		if strings.Contains(l.Text, "cart ready") {
			t.Fatalf("shown includes frontend: %+v", shown)
		}
	}
}

func TestLogsSwitchFrontendAndNative(t *testing.T) {
	ta := newTestApp(t, fakeapi.OnePhone)
	ta.sync()
	tt := openPixelLogs(t, ta)
	tt.Frame()
	before := append([]driver.LogLine(nil), ta.logs.lines...)
	if err := tt.Click("Frontend"); err != nil {
		t.Fatalf("no Frontend button: %v: %q", err, tt.Texts())
	}
	tt.Frame()
	if ta.logs.source.Normalize() != driver.LogSourceFrontend {
		t.Fatalf("source %q after Frontend", ta.logs.source)
	}
	mustHave(t, tt, "cart ready")
	if hasText(tt, "phone is ready") {
		t.Fatalf("native lines stayed on Frontend: %q", tt.Texts())
	}
	if len(ta.logs.lines) != len(before) {
		t.Fatalf("switching source reloaded the buffer: %d then %d", len(before), len(ta.logs.lines))
	}
	if err := tt.Click("Native"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if ta.logs.source.Normalize() != driver.LogSourceNative {
		t.Fatalf("source %q after Native", ta.logs.source)
	}
	mustHave(t, tt, "phone is ready", "[redacted]")
	if hasText(tt, "cart ready") {
		t.Fatalf("frontend line stayed on Native: %q", tt.Texts())
	}
	if len(ta.logs.lines) != len(before) {
		t.Fatalf("switching back reloaded the buffer: %d then %d", len(before), len(ta.logs.lines))
	}
}
