package gateway

import (
	"context"
	"fmt"

	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/screen"
)

// FrontApp is the app currently in front on a phone, when Pinky can tell.
type FrontApp struct {
	App driver.App
	PID int
}

// AppRuntimeLogs reads one app's persisted log for the person, not an
// agent's phone_logs (which still asks and stays in the agent's scope).
// Collection runs in the gateway only while an agent task is running.
// When q.Source is frontend, the frontend file is read
// (Chrome DevTools or Web Inspector lines, plus any process-log console
// lines already stored there). Values that look like passwords or tokens
// are hidden before a line is written.
func (g *Gateway) AppRuntimeLogs(ctx context.Context, deviceID string, q driver.LogQuery) (driver.LogResult, error) {
	view, err := g.PersonAppLogs(ctx, deviceID, q)
	return view.LogResult, err
}

// PersonAppLogs returns the persisted lines plus the frontend console
// status. It does not start capture: opening the log pane or reading
// files while the phone is idle must not begin collection.
func (g *Gateway) PersonAppLogs(ctx context.Context, deviceID string, q driver.LogQuery) (AppLogView, error) {
	if q.App.ID == "" {
		return AppLogView{}, errNoApp
	}
	if g.appLogs == nil {
		res, err := g.liveAppRuntimeLogs(ctx, deviceID, q)
		return AppLogView{LogResult: res}, err
	}
	if c := g.captureOf(deviceID); c != nil && g.agentTaskActive(deviceID) {
		g.collectOnce(c)
	}
	return g.ReadAppLogView(ctx, deviceID, q)
}

// EnsureAppLogCapture used to pin a selected app onto a running capture.
// The writer now follows the phone automatically for the whole lease;
// the Logs pane is view-only, so this is a no-op that only starts the
// auto writer when a task is already active and none is running yet.
func (g *Gateway) EnsureAppLogCapture(ctx context.Context, deviceID string, app driver.App) error {
	if !g.agentTaskActive(deviceID) {
		return nil
	}
	if g.captureOf(deviceID) != nil {
		return nil
	}
	return g.StartAppLogCapture(ctx, deviceID, driver.App{}, true)
}

// DeviceApps lists the apps installed on one phone, for the log pane's
// selector. Phones that cannot list their apps return an empty list.
func (g *Gateway) DeviceApps(ctx context.Context, deviceID string) ([]InstalledApp, error) {
	d, err := g.device(deviceID)
	if err != nil {
		return nil, err
	}
	dev := g.driverOf(d)
	if dev == nil {
		return nil, driver.ErrOffline
	}
	apps, err := dev.Apps(ctx)
	if err != nil {
		return nil, err
	}
	name := d.name()
	var out []InstalledApp
	for _, a := range apps {
		if a.ID == "" || a.CloneOf != nil {
			continue
		}
		_, blocked := g.policy.Blocked(screen.App{ID: a.ID, Name: a.Name})
		out = append(out, InstalledApp{ID: a.ID, Name: a.Name, Aliases: a.Aliases, Phone: name, System: a.System, Blocked: blocked})
	}
	return out, nil
}

// ForegroundApp is the app in front on the phone, when the driver can
// name it without a new screen walk. A zero App means it is not known.
func (g *Gateway) ForegroundApp(ctx context.Context, deviceID string) (FrontApp, error) {
	d, err := g.device(deviceID)
	if err != nil {
		return FrontApp{}, err
	}
	dev := g.driverOf(d)
	if dev == nil {
		return FrontApp{}, driver.ErrOffline
	}
	fg, ok := dev.(driver.ForegroundApper)
	if !ok {
		return FrontApp{}, nil
	}
	app, pid, err := fg.ForegroundApp(ctx)
	if err != nil {
		return FrontApp{}, err
	}
	return FrontApp{App: app, PID: pid}, nil
}

// liveAppRuntimeLogs is the in-memory read used when this gateway has no
// data directory and so cannot write files.
func (g *Gateway) liveAppRuntimeLogs(ctx context.Context, deviceID string, q driver.LogQuery) (driver.LogResult, error) {
	d, err := g.device(deviceID)
	if err != nil {
		return driver.LogResult{}, err
	}
	dev := g.driverOf(d)
	if dev == nil {
		return driver.LogResult{}, driver.ErrOffline
	}
	lg, ok := dev.(driver.AppLogger)
	if !ok {
		return driver.LogResult{}, fmt.Errorf("app logs: %w", driver.ErrUnsupported)
	}
	if q.App.ID == "" {
		return driver.LogResult{}, errNoApp
	}
	src := q.Source.Normalize()
	q.Source = ""
	if q.Max <= 0 || q.Max > runtimeLogMax {
		q.Max = runtimeLogMax
	}
	res, err := lg.AppLogs(ctx, q)
	if err != nil {
		return driver.LogResult{}, err
	}
	res.Lines = driver.FilterSource(res.Lines, src)
	for i := range res.Lines {
		res.Lines[i].Text = driver.RedactLogText(res.Lines[i].Text)
		res.Lines[i].Tag = driver.RedactLogText(res.Lines[i].Tag)
	}
	return res, nil
}
