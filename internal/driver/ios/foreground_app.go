package ios

import (
	"context"
	"time"

	"github.com/DIYgod/pinky/internal/driver"
)

// ForegroundApp implements driver.ForegroundApper. It prefers a live
// look at what the accessibility session knows of the foreground app,
// then a recent observation. SpringBoard (the home screen) is not a
// target app. When neither knows, the gateway's log writer may Observe
// the screen to name one; the Logs pane itself is view-only and does
// not drive that write path.
func (d *Device) ForegroundApp(ctx context.Context) (driver.App, int, error) {
	if app, ok := d.foregroundApp(ctx); ok && app.ID != "" && app.ID != springBoard {
		return driver.App{ID: app.ID, Name: app.Name}, 0, nil
	}
	d.mu.Lock()
	last, lastAt := d.lastFront, d.lastFrontAt
	known, knownAt := d.knownApp, d.knownAt
	d.mu.Unlock()
	now := time.Now()
	if last.ID != "" && last.ID != springBoard && now.Sub(lastAt) < lastFrontKeep {
		return driver.App{ID: last.ID, Name: last.Name}, 0, nil
	}
	if known.ID != "" && known.ID != springBoard && now.Sub(knownAt) < lastFrontKeep {
		return driver.App{ID: known.ID, Name: known.Name}, 0, nil
	}
	return driver.App{}, 0, nil
}
