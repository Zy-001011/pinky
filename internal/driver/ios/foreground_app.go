package ios

import (
	"context"
	"time"

	"github.com/DIYgod/pinky/internal/driver"
)

// ForegroundApp implements driver.ForegroundApper. It uses the app a
// recent observation already named (or the test hook), and does not
// start a new accessibility session: if Pinky has not looked at the
// screen lately, the log pane lets the person pick an app.
func (d *Device) ForegroundApp(ctx context.Context) (driver.App, int, error) {
	if d.foreground != nil {
		if app, ok := d.foregroundApp(ctx); ok && app.ID != "" && app.ID != springBoard {
			return driver.App{ID: app.ID, Name: app.Name}, 0, nil
		}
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
