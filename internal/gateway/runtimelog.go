package gateway

import (
	"context"
	"fmt"

	"github.com/DIYgod/pinky/internal/driver"
)

// runtimeLogMax is how many lines one read of a phone's runtime log
// returns. The newest are kept.
const runtimeLogMax = 2000

// RuntimeLogs reads the phone's recent runtime log for the person. Agents
// do not get this method: a phone's whole log can hold other apps' data.
// Values that look like passwords or tokens are hidden before the lines
// leave the gateway. The text is still the phone's own output.
func (g *Gateway) RuntimeLogs(ctx context.Context, deviceID string, q driver.LogQuery) (driver.LogResult, error) {
	d, err := g.device(deviceID)
	if err != nil {
		return driver.LogResult{}, err
	}
	dev := g.driverOf(d)
	if dev == nil {
		return driver.LogResult{}, driver.ErrOffline
	}
	lg, ok := dev.(driver.RuntimeLogger)
	if !ok {
		return driver.LogResult{}, fmt.Errorf("runtime logs: %w", driver.ErrUnsupported)
	}
	if q.Max <= 0 || q.Max > runtimeLogMax {
		q.Max = runtimeLogMax
	}
	q.App = driver.App{}
	res, err := lg.RuntimeLogs(ctx, q)
	for i := range res.Lines {
		res.Lines[i].Text = driver.RedactLogText(res.Lines[i].Text)
		res.Lines[i].Tag = driver.RedactLogText(res.Lines[i].Tag)
	}
	return res, err
}

// StopRuntimeLogs ends a phone's runtime log follow when the person
// closes the window. A driver that only dumps logs on each read is left
// alone.
func (g *Gateway) StopRuntimeLogs(deviceID string) {
	d, err := g.device(deviceID)
	if err != nil {
		return
	}
	dev := g.driverOf(d)
	if dev == nil {
		return
	}
	if s, ok := dev.(driver.RuntimeLogStopper); ok {
		s.StopRuntimeLogs()
	}
}
