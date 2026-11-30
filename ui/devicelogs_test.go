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
	ta.waitFor(t, "the default app", func() bool {
		return ta.logs.appID == "com.dinely.app" && ta.logs.show && ta.logs.enabled
	})
	return tt
}

func mustNotHaveLiveLogList(t *testing.T, tt *mg.Tester) {
	t.Helper()
	for _, label := range []string{"Copy", "Save", "Clear", "Pause", "Filter"} {
		if err := tt.Click(label); err == nil {
			t.Fatalf("the %s button is still there: %q", label, tt.Texts())
		}
	}
	if hasText(tt, "phone is ready") || hasText(tt, "cart ready") || hasText(tt, "message from the other app") {
		t.Fatalf("the live log list is still on screen: %q", tt.Texts())
	}
}

func TestAndroidLogsShowInTheTasksPane(t *testing.T) {
	ta := newTestApp(t, fakeapi.OnePhone)
	ta.sync()
	tt := openPixelLogs(t, ta)
	tt.Frame()
	mustHave(t, tt, "Logs", "Native", "Frontend", "Open file", "Open folder")
	mustNotHaveLiveLogList(t, tt)
	if ta.devices[0].Info.Platform != driver.Android {
		t.Fatalf("this test needs the Android phone, got %s", ta.devices[0].Info.Platform)
	}
}

func TestLogViewHideDoesNotStopCaptureOrDeleteFiles(t *testing.T) {
	ta := newTestApp(t, fakeapi.OnePhone)
	ta.sync()
	ta.sel = "pixel-9"
	tt := mg.NewTester(ta.view, 1280, 820)
	if err := tt.Click("Logs"); err != nil {
		t.Fatal(err)
	}
	ta.waitFor(t, "the default app", func() bool {
		return ta.logs.appID == "com.dinely.app" && ta.logs.show && ta.logs.enabled
	})
	if ta.api.AppLogCaptureStopCount() != 0 {
		t.Fatal("opening logs stopped the follow")
	}
	dir := ta.api.AppLogDir("pixel-9", "com.dinely.app")
	path := ta.api.AppLogFile("pixel-9", "com.dinely.app", driver.LogSourceNative)
	if dir == "" || path == "" {
		t.Fatal("no log file for Dinely")
	}
	// Seed lines should already be in today's file.
	if data, err := os.ReadFile(path); err != nil || !strings.Contains(string(data), "phone is ready") {
		t.Fatalf("Dinely's file missing seed lines: %v %q", err, data)
	}
	if err := tt.Click("Tasks"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !ta.logs.enabled || ta.logs.show {
		t.Fatalf("hiding the view stopped collecting or left the log pane up: enabled=%v show=%v", ta.logs.enabled, ta.logs.show)
	}
	if hasText(tt, "Open file") {
		t.Fatalf("the log pane stayed on the Tasks tab: %q", tt.Texts())
	}
	if err := ta.api.AppendRuntimeLog("pixel-9", driver.LogLine{
		Time: time.Unix(1_700_000_002, 0), PID: 300, Level: driver.LevelInfo, Tag: "Pinky", Text: "arrived while hidden",
	}); err != nil {
		t.Fatal(err)
	}
	// Collection is independent of the pane: the next Start/collect path may
	// have already written, but PersonAppLogs / a second open of Logs must
	// not have stopped capture or deleted the file.
	if ta.api.AppLogCaptureStopCount() != 0 {
		t.Fatalf("switching to Tasks stopped the follow: %d", ta.api.AppLogCaptureStopCount())
	}
	if err := tt.Click("Logs"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	mustHave(t, tt, "Open file", "Open folder")
	mustNotHaveLiveLogList(t, tt)
	if ta.api.AppLogCaptureStopCount() != 0 {
		t.Fatalf("showing the view again stopped the follow: %d", ta.api.AppLogCaptureStopCount())
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("hiding the tab deleted the file: %v", err)
	}
	if data, err := os.ReadFile(path); err != nil || !strings.Contains(string(data), "phone is ready") {
		t.Fatalf("hiding the tab wiped the file: %v %q", err, data)
	}
}

func TestCopySaveClearFilterPauseButtonsAreGone(t *testing.T) {
	ta := newTestApp(t, fakeapi.OnePhone)
	ta.sync()
	tt := openPixelLogs(t, ta)
	tt.Frame()
	mustNotHaveLiveLogList(t, tt)
	if err := tt.Click("Open file"); err != nil {
		t.Fatalf("no Open file: %v: %q", err, tt.Texts())
	}
	if err := tt.Click("Open folder"); err != nil {
		t.Fatalf("no Open folder: %v: %q", err, tt.Texts())
	}
}

func TestOpenLogFileOpensTodaysFile(t *testing.T) {
	ta := newTestApp(t, fakeapi.OnePhone)
	ta.sync()
	var opened, revealed []string
	ta.openPath = func(p string) { opened = append(opened, p) }
	ta.reveal = func(p string) { revealed = append(revealed, p) }
	tt := openPixelLogs(t, ta)
	tt.Frame()
	want := ta.api.AppLogFile("pixel-9", "com.dinely.app", driver.LogSourceNative)
	if want == "" {
		t.Fatal("no native file path")
	}
	if err := tt.Click("Open file"); err != nil {
		t.Fatalf("Open file: %v: %q", err, tt.Texts())
	}
	if len(opened) != 1 || opened[0] != want {
		t.Fatalf("opened %v, want %s", opened, want)
	}
	data, err := os.ReadFile(want)
	if err != nil || !strings.Contains(string(data), "phone is ready") {
		t.Fatalf("file %v %q", err, data)
	}
	if filepath.Base(want)[:7] != "native-" || filepath.Ext(want) != ".log" {
		t.Fatalf("name %s", want)
	}
}

func TestOpenLogFileWhenMissingRevealsFolder(t *testing.T) {
	ta := newTestApp(t, fakeapi.OnePhone)
	ta.sync()
	var opened, revealed []string
	ta.openPath = func(p string) { opened = append(opened, p) }
	ta.reveal = func(p string) { revealed = append(revealed, p) }
	tt := openPixelLogs(t, ta)
	tt.Frame()
	path := ta.api.AppLogFile("pixel-9", "com.dinely.app", driver.LogSourceFrontend)
	dir := ta.api.AppLogDir("pixel-9", "com.dinely.app")
	if path == "" || dir == "" {
		t.Fatal("no frontend path")
	}
	_ = os.Remove(path)
	if err := tt.Click("Frontend"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Open file"); err != nil {
		t.Fatal(err)
	}
	if len(opened) != 0 {
		t.Fatalf("opened a missing file: %v", opened)
	}
	if len(revealed) != 1 || revealed[0] != dir {
		t.Fatalf("revealed %v, want %s", revealed, dir)
	}
}

func TestOpenFileAndOpenFolderButtons(t *testing.T) {
	ta := newTestApp(t, fakeapi.OnePhone)
	ta.sync()
	var opened, revealed []string
	ta.openPath = func(p string) { opened = append(opened, p) }
	ta.reveal = func(p string) { revealed = append(revealed, p) }
	ta.sel = "pixel-9"
	tt := mg.NewTester(ta.view, 1280, 820)
	if err := tt.Click("More phone controls"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("App logs"); err != nil {
		t.Fatalf("no app logs: %v: %q", err, tt.Texts())
	}
	ta.waitFor(t, "the log pane", func() bool {
		return ta.logs.appID == "com.dinely.app" && ta.logs.show && ta.logs.enabled
	})
	tt.Frame()
	mustHave(t, tt, "Logs", "Open file", "Open folder", "Native")
	mustNotHaveLiveLogList(t, tt)
	if err := tt.Click("Open folder"); err != nil {
		t.Fatalf("no Open folder: %v: %q", err, tt.Texts())
	}
	dir := ta.api.AppLogDir("pixel-9", "com.dinely.app")
	if dir == "" || len(revealed) != 1 || revealed[0] != dir {
		t.Fatalf("revealed %v, dir %s", revealed, dir)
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

func TestLogsKeepASeparateFilePerApp(t *testing.T) {
	ta := newTestApp(t, fakeapi.OnePhone)
	ta.sync()
	var opened []string
	ta.openPath = func(p string) { opened = append(opened, p) }
	tt := openPixelLogs(t, ta)
	tt.Frame()
	dinely := ta.api.AppLogFile("pixel-9", "com.dinely.app", driver.LogSourceNative)
	chatter := ta.api.AppLogFile("pixel-9", "com.chatter.app", driver.LogSourceNative)
	if dinely == "" || chatter == "" || dinely == chatter {
		t.Fatalf("per-app files mixed: %q %q", dinely, chatter)
	}
	if filepath.Dir(dinely) == filepath.Dir(chatter) {
		t.Fatalf("apps share a folder: %s", filepath.Dir(dinely))
	}
	ddata, err := os.ReadFile(dinely)
	if err != nil || !strings.Contains(string(ddata), "phone is ready") {
		t.Fatalf("Dinely file %v %q", err, ddata)
	}
	if strings.Contains(string(ddata), "message from the other app") {
		t.Fatalf("Chatter's line is in Dinely's file: %q", ddata)
	}
	ta.selectLogApp("com.chatter.app", "Chatter", 0, false)
	tt.Frame()
	if err := tt.Click("Open file"); err != nil {
		t.Fatal(err)
	}
	if len(opened) != 1 || opened[0] != chatter {
		t.Fatalf("opened %v, want %s", opened, chatter)
	}
	cdata, err := os.ReadFile(chatter)
	if err != nil || !strings.Contains(string(cdata), "message from the other app") {
		t.Fatalf("Chatter file %v %q", err, cdata)
	}
	if strings.Contains(string(cdata), "phone is ready") || strings.Contains(string(cdata), "cart ready") {
		t.Fatalf("Dinely's lines are in Chatter's file: %q", cdata)
	}
}

func TestLogsDefaultToNative(t *testing.T) {
	ta := newTestApp(t, fakeapi.OnePhone)
	ta.sync()
	var opened []string
	ta.openPath = func(p string) { opened = append(opened, p) }
	tt := openPixelLogs(t, ta)
	tt.Frame()
	if ta.logs.source.Normalize() != driver.LogSourceNative {
		t.Fatalf("source %q, want native", ta.logs.source)
	}
	mustHave(t, tt, "Native", "Open file")
	mustNotHaveLiveLogList(t, tt)
	if err := tt.Click("Open file"); err != nil {
		t.Fatal(err)
	}
	if len(opened) != 1 || !strings.HasPrefix(filepath.Base(opened[0]), "native-") {
		t.Fatalf("opened %v", opened)
	}
}

func TestLogsSwitchFrontendAndNative(t *testing.T) {
	ta := newTestApp(t, fakeapi.OnePhone)
	ta.sync()
	var opened []string
	ta.openPath = func(p string) { opened = append(opened, p) }
	tt := openPixelLogs(t, ta)
	tt.Frame()
	if err := tt.Click("Frontend"); err != nil {
		t.Fatalf("no Frontend button: %v: %q", err, tt.Texts())
	}
	tt.Frame()
	if ta.logs.source.Normalize() != driver.LogSourceFrontend {
		t.Fatalf("source %q", ta.logs.source)
	}
	if err := tt.Click("Open file"); err != nil {
		t.Fatal(err)
	}
	if len(opened) != 1 || !strings.HasPrefix(filepath.Base(opened[0]), "frontend-") {
		t.Fatalf("frontend opened %v", opened)
	}
	front := opened[0]
	data, err := os.ReadFile(front)
	if err != nil || !strings.Contains(string(data), "cart ready") {
		t.Fatalf("frontend file %v %q", err, data)
	}
	if strings.Contains(string(data), "phone is ready") {
		t.Fatalf("native line in frontend file: %q", data)
	}
	if err := tt.Click("Native"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Open file"); err != nil {
		t.Fatal(err)
	}
	if len(opened) != 2 || !strings.HasPrefix(filepath.Base(opened[1]), "native-") {
		t.Fatalf("native opened %v", opened)
	}
	ndata, err := os.ReadFile(opened[1])
	if err != nil || !strings.Contains(string(ndata), "phone is ready") {
		t.Fatalf("native file %v %q", err, ndata)
	}
	if strings.Contains(string(ndata), "cart ready") {
		t.Fatalf("frontend line in native file: %q", ndata)
	}
}
