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

// AppRuntimeLogs reads one app's process log for the person, not an
// agent's phone_logs (which still asks and stays in the agent's scope).
// When q.Source is frontend, only WebView / JavaScript console lines of
// that app are kept. Values that look like passwords or tokens are
// hidden before the lines leave the gateway.
func (g *Gateway) AppRuntimeLogs(ctx context.Context, deviceID string, q driver.LogQuery) (driver.LogResult, error) {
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
		return driver.LogResult{}, fmt.Errorf("app logs: no app")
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
