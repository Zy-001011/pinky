package gateway

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DIYgod/pinky/internal/driver"
)

func waitCaptureLine(t *testing.T, g *Gateway, app driver.App, source driver.LogSource, text string) []driver.LogLine {
	t.Helper()
	var lines []driver.LogLine
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		lines, _, _ = g.appLogs.Read("pixel", app.ID, source, time.Time{}, 0)
		if hasLine(lines, text) {
			return lines
		}
		if c := g.captureOf("pixel"); c != nil {
			g.collectOnce(c)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("missing %q in %+v", text, lines)
	return lines
}

func TestAppLogCaptureStartsWithAnAgentTask(t *testing.T) {
	x := newExtraDev("pixel", "Pixel 9")
	x.appLogs = map[string][]driver.LogLine{
		"com.dinely.app": {{
			Time: time.Unix(1_700_000_000, 0), PID: 10, Level: driver.LevelInfo, Tag: "Dinely", Text: "opened the menu",
		}},
	}
	x.frontConsole = map[string][]driver.LogLine{
		"com.dinely.app": {{
			Time: time.Unix(1_700_000_001, 0), PID: 10, Level: driver.LevelInfo, Tag: "Console", Text: "cart ready",
		}},
	}
	x.front = driver.App{ID: "com.dinely.app", Name: "Dinely"}
	x.frontPID = 10
	g := newExtraGateway(t, x)
	waitUntilOnline := time.Now().Add(3 * time.Second)
	for time.Now().Before(waitUntilOnline) {
		if d := g.Devices(); len(d) == 1 && d[0].Status == DeviceIdle {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	app := driver.App{ID: "com.dinely.app", Name: "Dinely"}
	if err := g.StartAppLogCapture(context.Background(), "pixel", app, false); err != nil {
		t.Fatal(err)
	}
	if g.captureOf("pixel") != nil {
		t.Fatal("capture started while idle")
	}
	s, _ := connect(t, g, "Order lunch")
	if g.Devices()[0].Status == DeviceIdle || g.Devices()[0].TaskID == "" {
		t.Fatal("the phone stayed idle after connect")
	}
	if err := g.StartAppLogCapture(context.Background(), "pixel", app, true); err != nil {
		t.Fatal(err)
	}
	native := waitCaptureLine(t, g, app, driver.LogSourceNative, "opened the menu")
	if native[0].Text != "opened the menu" {
		t.Fatalf("native file %+v", native)
	}
	front, _, _ := g.appLogs.Read("pixel", app.ID, driver.LogSourceFrontend, time.Time{}, 0)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !hasLine(front, "cart ready") {
		front, _, _ = g.appLogs.Read("pixel", app.ID, driver.LogSourceFrontend, time.Time{}, 0)
		time.Sleep(20 * time.Millisecond)
	}
	if !hasLine(front, "cart ready") {
		t.Fatalf("frontend file %+v", front)
	}
	if !x.HasPersonLogs() {
		t.Fatal("the person's follow was not held")
	}
	dir := g.AppLogDir("pixel", app.ID)
	if filepath.Base(dir) == "com.dinely.app" || strings.HasSuffix(filepath.Base(dir), ".app") {
		t.Fatalf("folder uses a raw package name: %s", dir)
	}
	// Ending the agent's phone_logs mid-task must not drop the follow.
	x.StopAppLogs()
	if !x.HasPersonLogs() {
		t.Fatal("StopAppLogs dropped the person's follow")
	}
	x.mu.Lock()
	x.appLogs["com.dinely.app"] = append(x.appLogs["com.dinely.app"], driver.LogLine{
		Time: time.Unix(1_700_000_010, 0), PID: 10, Level: driver.LevelError, Tag: "Dinely", Text: "during the task",
	})
	x.mu.Unlock()
	waitCaptureLine(t, g, app, driver.LogSourceNative, "during the task")
	if res := s.Release(context.Background(), ReleaseRequest{}); res.IsError() {
		t.Fatalf("release: %+v", res)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && g.captureOf("pixel") != nil {
		time.Sleep(10 * time.Millisecond)
	}
	if g.captureOf("pixel") != nil {
		t.Fatal("capture kept running after the task ended")
	}
	if g.Devices()[0].Status != DeviceIdle {
		t.Fatalf("status %s, want idle", g.Devices()[0].Status)
	}
}

func TestAppLogCaptureDoesNotStartWhileIdle(t *testing.T) {
	x := newExtraDev("pixel", "Pixel 9")
	x.appLogs = map[string][]driver.LogLine{
		"com.dinely.app": {{
			Time: time.Unix(1, 0), PID: 1, Level: driver.LevelInfo, Tag: "Dinely", Text: "idle line",
		}},
	}
	g := newExtraGateway(t, x)
	app := driver.App{ID: "com.dinely.app", Name: "Dinely"}
	if err := g.StartAppLogCapture(context.Background(), "pixel", app, true); err != nil {
		t.Fatal(err)
	}
	if g.captureOf("pixel") != nil || g.agentTaskActive("pixel") {
		t.Fatal("capture or task while idle")
	}
	time.Sleep(50 * time.Millisecond)
	lines, _, err := g.appLogs.Read("pixel", app.ID, driver.LogSourceNative, time.Time{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if hasLine(lines, "idle line") {
		t.Fatalf("wrote a file while idle: %+v", lines)
	}
	view, err := g.PersonAppLogs(context.Background(), "pixel", driver.LogQuery{App: app})
	if err != nil {
		t.Fatal(err)
	}
	if g.captureOf("pixel") != nil {
		t.Fatal("reading the log started capture")
	}
	_, path, err := g.ReadAppLogFile(context.Background(), "pixel", app, driver.LogSourceNative)
	if err != nil {
		t.Fatal(err)
	}
	if path == "" {
		t.Fatal("no path")
	}
	if g.captureOf("pixel") != nil {
		t.Fatal("opening the file started capture")
	}
	_ = view
}

func TestAppLogCaptureFrontendUnavailable(t *testing.T) {
	x := newExtraDev("pixel", "Pixel 9")
	x.appLogs = map[string][]driver.LogLine{
		"com.dinely.app": {{Time: time.Unix(1, 0), PID: 1, Level: driver.LevelInfo, Tag: "A", Text: "native only"}},
	}
	x.frontReason = driver.FrontendNeedDebugging
	g := newExtraGateway(t, x)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if d := g.Devices(); len(d) == 1 && d[0].Status == DeviceIdle {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	connect(t, g, "Look")
	app := driver.App{ID: "com.dinely.app"}
	if err := g.StartAppLogCapture(context.Background(), "pixel", app, false); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && g.captureOf("pixel") == nil {
		time.Sleep(10 * time.Millisecond)
	}
	if g.captureOf("pixel") == nil {
		t.Fatal("no capture during the task")
	}
	g.watchFrontend(g.captureOf("pixel"))
	view, err := g.PersonAppLogs(context.Background(), "pixel", driver.LogQuery{App: app, Source: driver.LogSourceFrontend})
	if err != nil {
		t.Fatal(err)
	}
	if view.Frontend.Available || view.Frontend.Reason != driver.FrontendNeedDebugging {
		t.Fatalf("status %+v", view.Frontend)
	}
}

func TestAppLogStorePruneViaGateway(t *testing.T) {
	x := newExtraDev("pixel", "Pixel 9")
	g := newExtraGateway(t, x)
	app := driver.App{ID: "com.dinely.app"}
	oldDay := time.Now().AddDate(0, 0, -4)
	path := g.appLogs.File("pixel", app.ID, driver.LogSourceNative, oldDay)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, oldDay, oldDay); err != nil {
		t.Fatal(err)
	}
	n, err := g.appLogs.Prune(time.Now())
	if err != nil || n < 1 {
		t.Fatalf("prune %d %v", n, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("old file remains: %v", err)
	}
}

func hasLine(lines []driver.LogLine, text string) bool {
	for _, l := range lines {
		if strings.Contains(l.Text, text) {
			return true
		}
	}
	return false
}
