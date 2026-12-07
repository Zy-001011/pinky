package gateway

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/DIYgod/pinky/internal/driver"
)

// How often a running capture dumps native logs and retries a frontend
// attach, and how often it prunes files older than three days.
const (
	appLogCollectEvery = time.Second
	appLogPruneEvery   = time.Hour
	appLogViewMax      = 5000
	appLogSeenKeep     = 4000
)

// AppLogView is what the Tasks pane and the remote GET /logs read: the
// lines already on disk, and whether a real frontend console is attached.
type AppLogView struct {
	driver.LogResult
	Frontend driver.FrontendStatus
	Dir      string
}

type logCaptures struct {
	g  *Gateway
	mu sync.Mutex
	m  map[string]*logCapture // by device id
}

type logCapture struct {
	ctx    context.Context
	cancel context.CancelFunc
	id     string

	mu     sync.Mutex
	app    driver.App
	follow bool
	front  driver.FrontendStatus
	seen   map[string]struct{}
}

func newLogCaptures(g *Gateway) *logCaptures {
	return &logCaptures{g: g, m: map[string]*logCapture{}}
}

func (g *Gateway) stopAppLogCaptures() {
	if g.captures == nil {
		return
	}
	g.captures.mu.Lock()
	all := g.captures.m
	g.captures.m = map[string]*logCapture{}
	g.captures.mu.Unlock()
	for _, c := range all {
		appID := c.appID()
		c.cancel()
		g.releasePerson(c.id, appID)
	}
}

// StartAppLogCapture begins writing one app's native and frontend
// lines to files for the length of an agent task. It is a no-op while
// the phone is idle (no lease). The writer started by a lease uses
// follow=true and names the app itself (analyzeFrontApp); the Logs
// pane is view-only and must not call this to start or pin a write.
// A capture already running with follow=true keeps auto-following: a
// later call that would pin follow=false or swap the app is ignored.
func (g *Gateway) StartAppLogCapture(_ context.Context, deviceID string, app driver.App, follow bool) error {
	if g.captures == nil || deviceID == "" {
		return nil
	}
	if !g.agentTaskActive(deviceID) {
		return nil
	}
	if _, err := g.device(deviceID); err != nil {
		return err
	}
	g.captures.mu.Lock()
	defer g.captures.mu.Unlock()
	if c := g.captures.m[deviceID]; c != nil {
		c.mu.Lock()
		auto := c.follow
		c.mu.Unlock()
		if auto {
			// The lease writer follows the phone; view-only callers must
			// not pin it to a selected app or turn follow off.
			return nil
		}
		c.mu.Lock()
		prev := c.app.ID
		c.app, c.follow = app, follow
		c.mu.Unlock()
		if prev != app.ID {
			if prev != "" {
				g.releasePerson(deviceID, prev)
			}
			if app.ID != "" {
				g.holdPerson(deviceID, app.ID)
			}
		}
		return nil
	}
	ctx, cancel := context.WithCancel(g.ctx)
	c := &logCapture{
		ctx: ctx, cancel: cancel, id: deviceID,
		app: app, follow: follow, seen: map[string]struct{}{},
	}
	g.captures.m[deviceID] = c
	if app.ID != "" {
		g.holdPerson(deviceID, app.ID)
	}
	go c.run(g)
	return nil
}

// StopAppLogCapture ends the person's file-backed follow on that phone.
// It does not call StopAppLogs, so an agent's phone_logs follower stays.
func (g *Gateway) StopAppLogCapture(deviceID string) {
	if g.captures == nil || deviceID == "" {
		return
	}
	g.captures.mu.Lock()
	c := g.captures.m[deviceID]
	delete(g.captures.m, deviceID)
	g.captures.mu.Unlock()
	if c == nil {
		return
	}
	appID := c.appID()
	c.cancel()
	g.releasePerson(deviceID, appID)
}

func (c *logCapture) appCopy() (driver.App, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.app, c.follow
}

func (c *logCapture) appID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.app.ID
}

func (c *logCapture) setFront(st driver.FrontendStatus) {
	c.mu.Lock()
	c.front = st
	c.mu.Unlock()
}

func (c *logCapture) frontStatus() driver.FrontendStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.front
}

func (c *logCapture) run(g *Gateway) {
	if st := g.appLogs; st != nil {
		_, _ = st.Prune(time.Now())
	}
	tick := time.NewTicker(appLogCollectEvery)
	defer tick.Stop()
	pruneAt := time.Now().Add(appLogPruneEvery)
	if _, follow := c.appCopy(); follow {
		g.followFront(c)
	}
	g.collectOnce(c)
	go g.watchFrontend(c)
	nextFront := time.Now().Add(15 * time.Second)
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-tick.C:
			if _, follow := c.appCopy(); follow {
				g.followFront(c)
			}
			g.collectOnce(c)
			if !c.frontStatus().Available && time.Now().After(nextFront) {
				go g.watchFrontend(c)
				nextFront = time.Now().Add(15 * time.Second)
			}
			if time.Now().After(pruneAt) {
				if st := g.appLogs; st != nil {
					_, _ = st.Prune(time.Now())
				}
				pruneAt = time.Now().Add(appLogPruneEvery)
			}
		}
	}
}

func (g *Gateway) followFront(c *logCapture) {
	fg, err := g.analyzeFrontApp(c.ctx, c.id)
	if err != nil || fg.App.ID == "" {
		return
	}
	c.mu.Lock()
	prev := c.app.ID
	same := prev == fg.App.ID
	if !same {
		c.app = fg.App
	}
	c.mu.Unlock()
	if same {
		return
	}
	c.setFront(driver.FrontendStatus{})
	if prev != "" {
		g.releasePerson(c.id, prev)
	}
	g.holdPerson(c.id, fg.App.ID)
	go g.watchFrontend(c)
}

// springBoardID is the iPhone home screen; it is never a log target.
const springBoardID = "com.apple.springboard"

// analyzeFrontApp names the app in use for the automatic log writer.
// Android usually answers through ForegroundApp (dumpsys). On an iPhone,
// ForegroundApp may still be empty when no recent screen read named the
// app, so this Observes once to identify it. SpringBoard is skipped.
// The Logs pane does not call this; only the lease-scoped writer does.
func (g *Gateway) analyzeFrontApp(ctx context.Context, deviceID string) (FrontApp, error) {
	fg, err := g.ForegroundApp(ctx, deviceID)
	if err != nil {
		return FrontApp{}, err
	}
	if fg.App.ID != "" && fg.App.ID != springBoardID {
		return fg, nil
	}
	d, err := g.device(deviceID)
	if err != nil {
		return FrontApp{}, err
	}
	// Android names the focused package through ForegroundApp (dumpsys).
	// Observing here would add extra screen reads on every empty tick.
	// An iPhone often needs a real Observe when no recent read named the app.
	if d.info.Platform != driver.IOS {
		return FrontApp{}, nil
	}
	dev := g.driverOf(d)
	if dev == nil {
		return FrontApp{}, driver.ErrOffline
	}
	scr, err := dev.Observe(ctx, driver.ObserveOptions{})
	if err != nil {
		return FrontApp{}, err
	}
	if scr == nil || scr.App.ID == "" || scr.App.ID == springBoardID {
		return FrontApp{}, nil
	}
	return FrontApp{App: driver.App{ID: scr.App.ID, Name: scr.App.Name}}, nil
}

func (g *Gateway) collectOnce(c *logCapture) {
	if !g.agentTaskActive(c.id) {
		g.StopAppLogCapture(c.id)
		return
	}
	app, _ := c.appCopy()
	if app.ID == "" || c.ctx.Err() != nil {
		return
	}
	d, err := g.device(c.id)
	if err != nil {
		return
	}
	dev := g.driverOf(d)
	if dev == nil {
		return
	}
	lg, ok := dev.(driver.AppLogger)
	if !ok {
		return
	}
	res, err := lg.AppLogs(c.ctx, driver.LogQuery{App: app, Max: 20_000})
	if err != nil {
		return
	}
	var native, front []driver.LogLine
	for _, l := range res.Lines {
		l.Text = driver.RedactLogText(l.Text)
		l.Tag = driver.RedactLogText(l.Tag)
		if !c.note(l) {
			continue
		}
		if driver.IsFrontendLog(l) {
			front = append(front, l)
		} else {
			native = append(native, l)
		}
	}
	if st := g.appLogs; st != nil {
		_ = st.SetAppInfo(c.id, app.ID, app.Name)
		_ = st.Append(c.id, app.ID, driver.LogSourceNative, native)
		_ = st.Append(c.id, app.ID, driver.LogSourceFrontend, front)
	}
}

func (c *logCapture) note(l driver.LogLine) bool {
	key := l.Time.UTC().Format(time.RFC3339Nano) + "|" + itoa(l.PID) + "|" + string(l.Level) + "|" + l.Tag + "|" + l.Text
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.seen[key]; ok {
		return false
	}
	if len(c.seen) >= appLogSeenKeep {
		c.seen = map[string]struct{}{}
	}
	c.seen[key] = struct{}{}
	return true
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [16]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

func (g *Gateway) watchFrontend(c *logCapture) {
	app, _ := c.appCopy()
	if app.ID == "" || c.ctx.Err() != nil {
		return
	}
	d, err := g.device(c.id)
	if err != nil {
		c.setFront(driver.FrontendStatus{Reason: driver.FrontendUnsupported})
		return
	}
	dev := g.driverOf(d)
	if dev == nil {
		c.setFront(driver.FrontendStatus{Reason: driver.FrontendUnsupported})
		return
	}
	fc, ok := dev.(driver.FrontendConsole)
	if !ok {
		c.setFront(driver.FrontendStatus{Reason: driver.FrontendUnsupported})
		return
	}
	st, err := fc.WatchFrontendConsole(c.ctx, app, func(l driver.LogLine) {
		if c.appID() != app.ID {
			return
		}
		l.Text = driver.RedactLogText(l.Text)
		l.Tag = driver.RedactLogText(l.Tag)
		if !c.note(l) {
			return
		}
		if st := g.appLogs; st != nil {
			_ = st.Append(c.id, app.ID, driver.LogSourceFrontend, []driver.LogLine{l})
		}
	})
	if err != nil && st.Reason == "" && !st.Available {
		st.Reason = driver.FrontendNeedDebugging
	}
	c.setFront(st)
}

func (g *Gateway) holdPerson(deviceID, appID string) {
	d, err := g.device(deviceID)
	if err != nil {
		return
	}
	dev := g.driverOf(d)
	if r, ok := dev.(driver.PersonLogRefs); ok {
		r.HoldPersonLogs(appID)
	}
}

func (g *Gateway) releasePerson(deviceID, appID string) {
	d, err := g.device(deviceID)
	if err != nil {
		return
	}
	dev := g.driverOf(d)
	if r, ok := dev.(driver.PersonLogRefs); ok {
		r.ReleasePersonLogs(appID)
	}
}

func (g *Gateway) captureOf(deviceID string) *logCapture {
	if g.captures == nil {
		return nil
	}
	g.captures.mu.Lock()
	defer g.captures.mu.Unlock()
	return g.captures.m[deviceID]
}

// ReadAppLogView returns the persisted lines for one app and source.
// Collection does not start here; call StartAppLogCapture first.
func (g *Gateway) ReadAppLogView(_ context.Context, deviceID string, q driver.LogQuery) (AppLogView, error) {
	if q.App.ID == "" {
		return AppLogView{}, errNoApp
	}
	if _, err := g.device(deviceID); err != nil {
		return AppLogView{}, err
	}
	out := AppLogView{}
	if c := g.captureOf(deviceID); c != nil {
		out.Frontend = c.frontStatus()
		out.Live = true
	}
	if st := g.appLogs; st != nil {
		out.Dir = st.AppDir(deviceID, q.App.ID)
		lines, dropped, err := st.Read(deviceID, q.App.ID, q.Source, q.Since, viewMax(q.Max))
		if err != nil {
			return out, err
		}
		kept := lines[:0]
		for _, l := range lines {
			if q.Keep(l) {
				kept = append(kept, l)
			}
		}
		if cap(kept) == 0 && len(lines) == 0 {
			kept = []driver.LogLine{}
		}
		out.Lines, out.Dropped = kept, dropped
		return out, nil
	}
	return out, nil
}

// AppLogDir is the folder of one app's files on this computer.
func (g *Gateway) AppLogDir(deviceID, appID string) string {
	if g.appLogs == nil || deviceID == "" || appID == "" {
		return ""
	}
	return g.appLogs.AppDir(deviceID, appID)
}

func viewMax(max int) int {
	if max <= 0 || max > appLogViewMax {
		return appLogViewMax
	}
	return max
}

var errNoApp = fmt.Errorf("app logs: no app")

// AppLogFile is today's file for one app and source on this computer.
func (g *Gateway) AppLogFile(deviceID, appID string, source driver.LogSource) string {
	if g.appLogs == nil || deviceID == "" || appID == "" {
		return ""
	}
	return g.appLogs.File(deviceID, appID, source, time.Now())
}

// ReadAppLogFile returns the bytes of today's file for one app and
// source. It does not start capture, so opening a file while the phone
// is idle leaves collection off. A missing file is not an error: data
// is nil and the path is still returned so the caller can open the
// folder instead.
func (g *Gateway) ReadAppLogFile(_ context.Context, deviceID string, app driver.App, source driver.LogSource) (data []byte, path string, err error) {
	if app.ID == "" {
		return nil, "", errNoApp
	}
	if g.appLogs == nil {
		return nil, "", fmt.Errorf("app logs: no data directory")
	}
	if c := g.captureOf(deviceID); c != nil && g.agentTaskActive(deviceID) {
		g.collectOnce(c)
	}
	path = g.AppLogFile(deviceID, app.ID, source)
	if path == "" {
		return nil, "", errNoApp
	}
	data, err = os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, path, nil
		}
		return nil, path, err
	}
	return data, path, nil
}

// agentTaskActive reports whether an AI-agent task (a lease) is running
// on this phone. That is when the sidebar leaves 空闲 / Idle.
func (g *Gateway) agentTaskActive(deviceID string) bool {
	if g == nil || deviceID == "" {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	d := g.devices[deviceID]
	return d != nil && d.lease != nil && !d.lease.ended
}

// syncAppLogCapture starts the automatic log writer while a task is
// running, and stops it when the phone is idle again. The writer names
// the front app itself; the Logs pane does not start or stop it. It
// must not be called while g.mu is held.
func (g *Gateway) syncAppLogCapture(deviceID string) {
	if g.agentTaskActive(deviceID) {
		_ = g.StartAppLogCapture(context.Background(), deviceID, driver.App{}, true)
		return
	}
	g.StopAppLogCapture(deviceID)
}
