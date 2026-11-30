package gateway

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DIYgod/pinky/internal/applogstore"
	"github.com/DIYgod/pinky/internal/driver"
)

func TestAppLogCaptureWritesFilesWithoutATask(t *testing.T) {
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
	g := newExtraGateway(t, x)
	app := driver.App{ID: "com.dinely.app", Name: "Dinely"}
	if err := g.StartAppLogCapture(context.Background(), "pixel", app, false); err != nil {
		t.Fatal(err)
	}
	// No session / task is running.
	deadline := time.Now().Add(2 * time.Second)
	var native, front []driver.LogLine
	for time.Now().Before(deadline) {
		native, _, _ = g.appLogs.Read("pixel", app.ID, driver.LogSourceNative, time.Time{}, 0)
		front, _, _ = g.appLogs.Read("pixel", app.ID, driver.LogSourceFrontend, time.Time{}, 0)
		if len(native) >= 1 && len(front) >= 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(native) < 1 || native[0].Text != "opened the menu" {
		t.Fatalf("native file %+v", native)
	}
	if len(front) < 1 || !strings.Contains(front[0].Text, "cart ready") {
		t.Fatalf("frontend file %+v", front)
	}
	if !x.HasPersonLogs() {
		t.Fatal("the person's follow was not held")
	}
	view, err := g.PersonAppLogs(context.Background(), "pixel", driver.LogQuery{App: app, Source: driver.LogSourceFrontend})
	if err != nil {
		t.Fatal(err)
	}
	if !view.Frontend.Available {
		t.Fatalf("frontend status %+v", view.Frontend)
	}
	if view.Dir == "" || !strings.Contains(view.Dir, applogstore.DirName) {
		t.Fatalf("dir %q", view.Dir)
	}
	if _, err := os.Stat(view.Dir); err != nil {
		t.Fatal(err)
	}
	// Ending a task's StopAppLogs must not drop the person's files or hold.
	x.StopAppLogs()
	if !x.HasPersonLogs() {
		t.Fatal("StopAppLogs dropped the person's follow")
	}
	x.mu.Lock()
	x.appLogs["com.dinely.app"] = append(x.appLogs["com.dinely.app"], driver.LogLine{
		Time: time.Unix(1_700_000_010, 0), PID: 10, Level: driver.LevelError, Tag: "Dinely", Text: "after the task",
	})
	x.mu.Unlock()
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		native, _, _ = g.appLogs.Read("pixel", app.ID, driver.LogSourceNative, time.Time{}, 0)
		if hasLine(native, "after the task") {
			break
		}
		if c := g.captureOf("pixel"); c != nil {
			g.collectOnce(c)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !hasLine(native, "after the task") {
		t.Fatalf("collection stopped after StopAppLogs: %+v", native)
	}
}

func TestAppLogCaptureFrontendUnavailable(t *testing.T) {
	x := newExtraDev("pixel", "Pixel 9")
	x.appLogs = map[string][]driver.LogLine{
		"com.dinely.app": {{Time: time.Unix(1, 0), PID: 1, Level: driver.LevelInfo, Tag: "A", Text: "native only"}},
	}
	x.frontReason = driver.FrontendNeedDebugging
	g := newExtraGateway(t, x)
	app := driver.App{ID: "com.dinely.app"}
	if err := g.StartAppLogCapture(context.Background(), "pixel", app, false); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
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
