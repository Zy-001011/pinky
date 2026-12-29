package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mg "github.com/egoist/mygo/ui"

	"github.com/DIYgod/pinky/internal/applogstore"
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

func startPixelTask(t *testing.T, ta *testApp) {
	t.Helper()
	if err := ta.api.StartAgentTask("pixel-9"); err != nil {
		t.Fatal(err)
	}
	ta.sync()
}

func idlePixel(t *testing.T, ta *testApp) {
	t.Helper()
	ta.api.EndAgentTask("pixel-9")
	ta.sync()
	if ta.api.AppLogCapturing("pixel-9") {
		t.Fatal("capture still on after returning to idle")
	}
	d := ta.device("pixel-9")
	if d == nil || d.Status != gateway.DeviceIdle || d.TaskID != "" {
		t.Fatalf("phone was not idle: %+v", d)
	}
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
	idlePixel(t, ta)
	tt := openPixelLogs(t, ta)
	tt.Frame()
	mustHave(t, tt, "Logs", "Native", "Frontend", "Open file", "Open folder")
	mustNotHaveLiveLogList(t, tt)
	mustHave(t, tt, "only while an agent task is running")
	if ta.devices[0].Info.Platform != driver.Android {
		t.Fatalf("this test needs the Android phone, got %s", ta.devices[0].Info.Platform)
	}
}

func TestOpeningLogsAloneDoesNotStartCapture(t *testing.T) {
	ta := newTestApp(t, fakeapi.OnePhone)
	ta.sync()
	idlePixel(t, ta)
	tt := openPixelLogs(t, ta)
	tt.Frame()
	if ta.api.AppLogCapturing("pixel-9") {
		t.Fatal("opening the Logs tab started capture while idle")
	}
	if ta.devices[0].Status != gateway.DeviceIdle || ta.devices[0].TaskID != "" {
		t.Fatalf("phone was not idle: %+v", ta.devices[0])
	}
	if ta.api.AppLogCaptureStopCount() != 0 {
		t.Fatal("opening logs stopped a follow")
	}
}

func TestCaptureStartsWithAgentTaskAndStopsWhenIdle(t *testing.T) {
	ta := newTestApp(t, fakeapi.OnePhone)
	ta.sync()
	idlePixel(t, ta)
	tt := openPixelLogs(t, ta)
	if ta.api.AppLogCapturing("pixel-9") {
		t.Fatal("capture already on")
	}
	startPixelTask(t, ta)
	if ta.devices[0].Status == gateway.DeviceIdle || ta.devices[0].TaskID == "" {
		t.Fatal("the phone stayed idle")
	}
	if !ta.api.AppLogCapturing("pixel-9") {
		t.Fatal("capture did not start with the agent task")
	}
	path := ta.api.AppLogFile("pixel-9", "com.dinely.app", driver.LogSourceNative)
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "phone is ready") {
		t.Fatalf("task did not write the file: %v %q", err, data)
	}
	if filepath.Base(filepath.Dir(path)) == "com.dinely.app" || strings.HasSuffix(filepath.Base(filepath.Dir(path)), ".app") {
		t.Fatalf("folder uses a raw package name: %s", path)
	}
	if err := ta.api.AppendRuntimeLog("pixel-9", driver.LogLine{
		Time: time.Unix(1_700_000_002, 0), PID: 300, Level: driver.LevelInfo, Tag: "Pinky", Text: "during the task",
	}); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "during the task") {
		t.Fatalf("collection stopped mid-task: %v %q", err, data)
	}
	ta.api.EndAgentTask("pixel-9")
	ta.sync()
	if ta.devices[0].Status != gateway.DeviceIdle {
		t.Fatalf("status %s, want idle", ta.devices[0].Status)
	}
	if ta.api.AppLogCapturing("pixel-9") {
		t.Fatal("capture kept running after the phone returned to idle")
	}
	if ta.api.AppLogCaptureStopCount() == 0 {
		t.Fatal("ending the task did not stop capture")
	}
	// Existing files remain, and opening the pane does not start capture again.
	tt.Frame()
	if ta.api.AppLogCapturing("pixel-9") {
		t.Fatal("the Logs pane restarted capture while idle")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("ending the task deleted the file: %v", err)
	}
}

func TestLogViewHideDoesNotStopCaptureDuringATask(t *testing.T) {
	ta := newTestApp(t, fakeapi.OnePhone)
	ta.sync()
	startPixelTask(t, ta)
	ta.sel = "pixel-9"
	tt := mg.NewTester(ta.view, 1280, 820)
	if err := tt.Click("Logs"); err != nil {
		t.Fatal(err)
	}
	ta.waitFor(t, "the default app", func() bool {
		return ta.logs.appID == "com.dinely.app" && ta.logs.show && ta.logs.enabled
	})
	path := ta.api.AppLogFile("pixel-9", "com.dinely.app", driver.LogSourceNative)
	if err := tt.Click("Tasks"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !ta.logs.enabled || ta.logs.show {
		t.Fatalf("hiding the view dropped the pane state: enabled=%v show=%v", ta.logs.enabled, ta.logs.show)
	}
	if !ta.api.AppLogCapturing("pixel-9") {
		t.Fatal("switching to Tasks stopped capture during a task")
	}
	if err := ta.api.AppendRuntimeLog("pixel-9", driver.LogLine{
		Time: time.Unix(1_700_000_002, 0), PID: 300, Level: driver.LevelInfo, Tag: "Pinky", Text: "arrived while hidden",
	}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "arrived while hidden") {
		t.Fatalf("hidden collection failed: %v %q", err, data)
	}
	if err := tt.Click("Logs"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	mustHave(t, tt, "Open file", "Open folder")
	mustNotHaveLiveLogList(t, tt)
	if !ta.api.AppLogCapturing("pixel-9") {
		t.Fatal("showing the view again stopped capture")
	}
}

func TestCopySaveClearFilterPauseButtonsAreGone(t *testing.T) {
	ta := newTestApp(t, fakeapi.OnePhone)
	ta.sync()
	idlePixel(t, ta)
	tt := openPixelLogs(t, ta)
	tt.Frame()
	mustNotHaveLiveLogList(t, tt)
	if err := tt.Click("Open file"); err != nil {
		t.Fatalf("no Open file: %v: %q", err, tt.Texts())
	}
	if err := tt.Click("Open folder"); err != nil {
		t.Fatalf("no Open folder: %v: %q", err, tt.Texts())
	}
	if ta.api.AppLogCapturing("pixel-9") {
		t.Fatal("Open file/folder started capture while idle")
	}
}

func TestOpenLogFileOpensTodaysFile(t *testing.T) {
	ta := newTestApp(t, fakeapi.OnePhone)
	ta.sync()
	var opened, revealed []string
	ta.openPath = func(p string) { opened = append(opened, p) }
	ta.reveal = func(p string) { revealed = append(revealed, p) }
	startPixelTask(t, ta)
	ta.api.EndAgentTask("pixel-9")
	ta.sync()
	tt := openPixelLogs(t, ta)
	tt.Frame()
	want := ta.api.AppLogFile("pixel-9", "com.dinely.app", driver.LogSourceNative)
	if want == "" {
		t.Fatal("no native file path")
	}
	if applogstore.PathName("com.dinely.app") == "com.dinely.app" {
		t.Fatal("package name was not sanitized")
	}
	if err := tt.Click("Open file"); err != nil {
		t.Fatalf("Open file: %v: %q", err, tt.Texts())
	}
	if len(opened) != 1 || opened[0] != want {
		t.Fatalf("opened %v, want %s", opened, want)
	}
	if ta.api.AppLogCapturing("pixel-9") {
		t.Fatal("Open file started capture while idle")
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
	startPixelTask(t, ta)
	ta.api.EndAgentTask("pixel-9")
	ta.sync()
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
	if ta.api.AppLogCapturing("pixel-9") {
		t.Fatal("Open file started capture while idle")
	}
}

func TestOpenFileAndOpenFolderButtons(t *testing.T) {
	ta := newTestApp(t, fakeapi.OnePhone)
	ta.sync()
	var opened, revealed []string
	ta.openPath = func(p string) { opened = append(opened, p) }
	ta.reveal = func(p string) { revealed = append(revealed, p) }
	startPixelTask(t, ta)
	ta.api.EndAgentTask("pixel-9")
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
	if isBundle := strings.HasSuffix(filepath.Base(dir), ".app"); isBundle {
		t.Fatalf("folder looks like a bundle: %s", dir)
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
	startPixelTask(t, ta)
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
	if strings.HasSuffix(filepath.Base(filepath.Dir(dinely)), ".app") || strings.HasSuffix(filepath.Base(filepath.Dir(chatter)), ".app") {
		t.Fatalf("a folder looks like a bundle: %s %s", dinely, chatter)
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
	startPixelTask(t, ta)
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
	startPixelTask(t, ta)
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

func TestLogsPaneDoesNotRetargetCapture(t *testing.T) {
	ta := newTestApp(t, fakeapi.OnePhone)
	ta.sync()
	startPixelTask(t, ta)
	if !ta.api.AppLogCapturing("pixel-9") {
		t.Fatal("lease did not start capture")
	}
	before := ta.api.AppLogFile("pixel-9", "com.dinely.app", driver.LogSourceNative)
	if before == "" {
		t.Fatal("no dinely file path")
	}
	ta.sel = "pixel-9"
	tt := mg.NewTester(ta.view, 1280, 820)
	if err := tt.Click("Logs"); err != nil {
		t.Fatal(err)
	}
	ta.waitFor(t, "the default app", func() bool {
		return ta.logs.appID == "com.dinely.app" && ta.logs.show
	})
	// Viewing another app must not retarget the writer off Dinely.
	ta.selectLogApp("com.other.app", "Other", 0, false)
	tt.Frame()
	if ta.logs.appID != "com.other.app" {
		t.Fatalf("view selection = %q", ta.logs.appID)
	}
	if !ta.api.AppLogCapturing("pixel-9") {
		t.Fatal("selecting an app stopped capture")
	}
	// Writer should still be on the front/analyzed app (Dinely).
	if err := ta.api.AppendRuntimeLog("pixel-9", driver.LogLine{
		Time: time.Unix(1_700_000_010, 0), PID: 300, Level: driver.LevelInfo, Tag: "Pinky", Text: "still dinely",
	}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(before)
	if err != nil || !strings.Contains(string(data), "still dinely") {
		t.Fatalf("writer left Dinely after viewing another app: %v %q", err, data)
	}
	other := ta.api.AppLogFile("pixel-9", "com.other.app", driver.LogSourceNative)
	if other != "" {
		if b, err := os.ReadFile(other); err == nil && strings.Contains(string(b), "still dinely") {
			t.Fatal("selecting an app retargeted writes to the viewed app")
		}
	}
}
