package ui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	mg "github.com/egoist/mygo/ui"

	"github.com/DIYgod/pinky/cmd/pinky/locales"
	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/gateway"
	"github.com/DIYgod/pinky/internal/remotepinky"
	"github.com/DIYgod/pinky/internal/secret"
)

// A phone's app log, for the person: one selected app's native process
// lines (the default) or its WebView / JS console, including a phone
// held by another Pinky over Remote agents. Lines are written to files
// in Pinky's data folder as they arrive and kept for three days; the
// pane tails those files. Agents do not get this view. Values that look
// like passwords or tokens are hidden before a line is written.

type appRuntimeLogger interface {
	AppRuntimeLogs(ctx context.Context, deviceID string, q driver.LogQuery) (driver.LogResult, error)
}

type personAppLogger interface {
	PersonAppLogs(ctx context.Context, deviceID string, q driver.LogQuery) (gateway.AppLogView, error)
}

type appLogCapturer interface {
	StartAppLogCapture(ctx context.Context, deviceID string, app driver.App, follow bool) error
	StopAppLogCapture(deviceID string)
	AppLogDir(deviceID, appID string) string
}

type deviceAppLister interface {
	DeviceApps(ctx context.Context, deviceID string) ([]gateway.InstalledApp, error)
}

type foregroundAppReader interface {
	ForegroundApp(ctx context.Context, deviceID string) (gateway.FrontApp, error)
}

// logsState is the log pane that shares the Tasks area. enabled means
// Pinky is collecting lines, even while the Tasks tab is showing. show
// is whether the log view itself is on screen. Closing the view only
// clears show; turning logs off, or losing the phone, stops the follow.
type logsState struct {
	enabled    bool
	show       bool
	filterOpen bool
	id         string
	name       string
	platform   driver.Platform
	filter     string
	level      driver.LogLevel
	source     driver.LogSource // native is the default
	appID      string
	appName    string
	pid        int
	follow     bool // follow the app in front; off once the person picks one
	apps       []gateway.InstalledApp
	frontID    string
	frontName  string
	lines      []driver.LogLine
	dropped    int
	live       bool
	loading    bool
	fetched    time.Time
	err        string
	emptyHint  string
	frontSt    driver.FrontendStatus
	dir        string
	seq        int
}

// logsRefresh is how often a collecting pane asks for new lines.
const logsRefresh = 3 * time.Second

func (a *app) logsSupported(d gateway.DeviceView) bool {
	if d.Info.ID == "" || d.Status == gateway.DeviceOffline || d.Info.State == driver.StateOffline {
		return false
	}
	return d.Features.Logs
}

// showLogPanel turns logs on for the phone and shows them in the Tasks
// pane. A follow that is already running for this phone is left alone,
// so switching back from Tasks does not reload from scratch.
func (a *app) showLogPanel(d gateway.DeviceView) {
	same := a.logs.enabled && a.logs.id == d.Info.ID
	a.logs.show = true
	if !same {
		a.startLogs(d)
		return
	}
	a.logs.name = d.Info.Name
	a.logs.platform = d.Info.Platform
	if !a.logs.loading && (a.logs.fetched.IsZero() || time.Since(a.logs.fetched) >= logsRefresh) {
		a.fetchLogs()
	}
}

// hideLogView switches back to the Tasks list without stopping the
// follow or dropping the buffer.
func (a *app) hideLogView() {
	a.logs.show = false
}

// startLogs begins collecting for the phone. The previous phone's follow
// is stopped first. The selector defaults to the app in front when known,
// and native (not frontend) is the default source.
func (a *app) startLogs(d gateway.DeviceView) {
	if a.logs.enabled && a.logs.id != "" && a.logs.id != d.Info.ID {
		a.stopLogFollow(a.logs.id)
	}
	filter, level, filterOpen, source := a.logs.filter, a.logs.level, a.logs.filterOpen, a.logs.source.Normalize()
	a.logs = logsState{
		enabled:    true,
		show:       a.logs.show,
		filter:     filter,
		level:      level,
		filterOpen: filterOpen,
		source:     source,
		follow:     true,
		id:         d.Info.ID,
		name:       d.Info.Name,
		platform:   d.Info.Platform,
	}
	a.startLogCapture(d.Info.ID, driver.App{}, true)
	a.refreshLogContext()
	a.fetchLogs()
}

// stopLogs turns the feature off: the follow ends, the view hides, and
// the buffer is dropped.
func (a *app) stopLogs() {
	if a.logs.id != "" && a.logs.enabled {
		a.stopLogFollow(a.logs.id)
	}
	filter, level, filterOpen, source := a.logs.filter, a.logs.level, a.logs.filterOpen, a.logs.source
	a.logs = logsState{filter: filter, level: level, filterOpen: filterOpen, source: source}
}

func (a *app) stopLogFollow(id string) {
	if id == "" {
		return
	}
	if remote, ok := remotepinky.DecodeID(id); ok {
		go a.stopRemoteCapture(remote)
		return
	}
	if c, ok := a.api.(appLogCapturer); ok {
		c.StopAppLogCapture(id)
	}
}

func (a *app) startLogCapture(id string, app driver.App, follow bool) {
	if id == "" {
		return
	}
	if remote, ok := remotepinky.DecodeID(id); ok {
		go a.startRemoteCapture(remote, app, follow)
		return
	}
	if c, ok := a.api.(appLogCapturer); ok {
		ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
		defer cancel()
		_ = c.StartAppLogCapture(ctx, id, app, follow)
	}
}

func (a *app) startRemoteCapture(remoteID string, app driver.App, follow bool) {
	store := a.secrets()
	if !secret.Supported(store) {
		return
	}
	ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
	defer cancel()
	token, err := secret.Get(ctx, store, secret.RemotePinkyTokenAccount)
	if err != nil || token == "" {
		return
	}
	_ = remotepinky.StartCapture(ctx, a.settings.RemotePinkyURL, token, remoteID, remotepinky.CaptureQuery{App: app.ID, Follow: follow}, nil)
}

func (a *app) stopRemoteCapture(remoteID string) {
	store := a.secrets()
	if !secret.Supported(store) {
		return
	}
	ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
	defer cancel()
	token, err := secret.Get(ctx, store, secret.RemotePinkyTokenAccount)
	if err != nil || token == "" {
		return
	}
	_ = remotepinky.StopCapture(ctx, a.settings.RemotePinkyURL, token, remoteID, nil)
}

// openLogs is the ⋯ menu entry: it opens the log pane, not a dialog.
func (a *app) openLogs(d gateway.DeviceView) {
	a.showLogPanel(d)
}

func (a *app) fetchLogs() {
	st := &a.logs
	if !st.enabled || st.id == "" {
		return
	}
	if st.appID == "" {
		// Still waiting for the app in front, or the person has not picked.
		st.loading = false
		return
	}
	first := len(st.lines) == 0 && st.err == ""
	if first {
		st.loading = true
	}
	st.seq++
	seq := st.seq
	id, appID, source, name, follow := st.id, st.appID, st.source, st.appName, st.follow
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
		defer cancel()
		a.startLogCapture(id, driver.App{ID: appID, Name: name}, follow)
		view, err := a.readLogView(ctx, id, appID, source)
		a.post(func() {
			if !a.logs.enabled || a.logs.id != id || a.logs.appID != appID || a.logs.seq != seq {
				return
			}
			a.logs.loading = false
			a.logs.fetched = time.Now()
			if err != nil {
				// Keep the lines already on screen; the files are the
				// source of truth and a failed poll must not wipe them.
				a.logs.err = locales.PhoneRuntimeLogsUnsupported(err.Error())
				return
			}
			a.logs.err = ""
			for i := range view.Lines {
				view.Lines[i].Text = driver.RedactLogText(view.Lines[i].Text)
				view.Lines[i].Tag = driver.RedactLogText(view.Lines[i].Tag)
			}
			a.logs.lines = view.Lines
			a.logs.dropped = view.Dropped
			a.logs.frontSt = view.Frontend
			if view.Dir != "" {
				a.logs.dir = view.Dir
			}
			if a.logs.pid == 0 {
				a.logs.pid = lastLogPID(view.Lines)
			}
		})
	}()
}

func lastLogPID(lines []driver.LogLine) int {
	for i := len(lines) - 1; i >= 0; i-- {
		if lines[i].PID > 0 {
			return lines[i].PID
		}
	}
	return 0
}

func (a *app) readLogView(ctx context.Context, id, appID string, source driver.LogSource) (gateway.AppLogView, error) {
	q := driver.LogQuery{App: driver.App{ID: appID, Name: a.logs.appName}, Max: 5000, Source: source}
	if remote, ok := remotepinky.DecodeID(id); ok {
		store := a.secrets()
		if !secret.Supported(store) {
			return gateway.AppLogView{}, fmt.Errorf("%s", locales.PhoneRuntimeLogsNone())
		}
		token, err := secret.Get(ctx, store, secret.RemotePinkyTokenAccount)
		if err != nil {
			return gateway.AppLogView{}, err
		}
		return remotepinky.LogView(ctx, a.settings.RemotePinkyURL, token, remote, remotepinky.LogQuery{App: appID, Source: source}, nil)
	}
	if lg, ok := a.api.(personAppLogger); ok {
		return lg.PersonAppLogs(ctx, id, q)
	}
	lg, ok := a.api.(appRuntimeLogger)
	if !ok {
		return gateway.AppLogView{}, fmt.Errorf("%s", locales.PhoneRuntimeLogsNone())
	}
	res, err := lg.AppRuntimeLogs(ctx, id, q)
	return gateway.AppLogView{LogResult: res}, err
}

func (a *app) refreshLogContext() {
	st := &a.logs
	if !st.enabled || st.id == "" {
		return
	}
	id := st.id
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
		defer cancel()
		apps, front, pid, err := a.loadLogApps(ctx, id)
		a.post(func() {
			if !a.logs.enabled || a.logs.id != id {
				return
			}
			if err != nil && len(apps) == 0 && a.logs.appID == "" {
				a.logs.err = locales.PhoneRuntimeLogsUnsupported(err.Error())
				return
			}
			if len(apps) > 0 {
				a.logs.apps = apps
			}
			if front.ID != "" {
				a.logs.frontID, a.logs.frontName = front.ID, nonEmpty(front.Name, front.ID)
			}
			if a.logs.appID == "" && front.ID != "" {
				a.selectLogApp(front.ID, nonEmpty(front.Name, front.ID), pid, true)
				a.fetchLogs()
				return
			}
			if a.logs.follow && front.ID != "" && front.ID != a.logs.appID {
				a.selectLogApp(front.ID, nonEmpty(front.Name, front.ID), pid, true)
				a.fetchLogs()
				return
			}
			if front.ID != "" && front.ID == a.logs.appID && pid > 0 {
				a.logs.pid = pid
			}
		})
	}()
}

func (a *app) loadLogApps(ctx context.Context, id string) (apps []gateway.InstalledApp, front driver.App, pid int, err error) {
	if remote, ok := remotepinky.DecodeID(id); ok {
		store := a.secrets()
		if !secret.Supported(store) {
			return nil, driver.App{}, 0, fmt.Errorf("%s", locales.PhoneRuntimeLogsNone())
		}
		token, err := secret.Get(ctx, store, secret.RemotePinkyTokenAccount)
		if err != nil {
			return nil, driver.App{}, 0, err
		}
		res, err := remotepinky.Apps(ctx, a.settings.RemotePinkyURL, token, remote, nil)
		if err != nil {
			return nil, driver.App{}, 0, err
		}
		return res.Apps, driver.App{ID: res.Current.ID, Name: res.Current.Name, System: res.Current.System}, res.PID, nil
	}
	if l, ok := a.api.(deviceAppLister); ok {
		apps, err = l.DeviceApps(ctx, id)
		if err != nil {
			return nil, driver.App{}, 0, err
		}
	}
	if f, ok := a.api.(foregroundAppReader); ok {
		fg, ferr := f.ForegroundApp(ctx, id)
		if ferr != nil && err == nil {
			err = ferr
		}
		front, pid = fg.App, fg.PID
	}
	return apps, front, pid, err
}

// selectLogApp changes the selected app. When follow is false, a later
// change of the app in front is ignored until the person turns Follow on.
func (a *app) selectLogApp(id, name string, pid int, follow bool) {
	same := a.logs.appID == id
	a.logs.appID = id
	a.logs.appName = name
	a.logs.follow = follow
	if pid > 0 {
		a.logs.pid = pid
	} else if !same {
		a.logs.pid = 0
	}
	if !same {
		a.logs.lines = nil
		a.logs.dropped = 0
		a.logs.fetched = time.Time{}
		a.logs.err = ""
		a.logs.emptyHint = ""
		a.logs.dir = ""
		a.logs.frontSt = driver.FrontendStatus{}
	}
}

func (st *logsState) shown() []driver.LogLine {
	q := driver.LogQuery{Filter: strings.TrimSpace(st.filter), Level: st.level, Source: st.source}
	var out []driver.LogLine
	for _, l := range st.lines {
		if q.Keep(l) && st.source.Keep(l) {
			out = append(out, l)
		}
	}
	return out
}

func formatLogLine(l driver.LogLine) string {
	ts := "--:--:--.---"
	if !l.Time.IsZero() {
		ts = l.Time.Format("15:04:05.000")
	}
	tag := l.Tag
	if tag == "" {
		tag = "-"
	}
	return fmt.Sprintf("%s %d %s %s: %s", ts, l.PID, l.Level.Letter(), tag, l.Text)
}

func formatLogLines(lines []driver.LogLine) string {
	var b strings.Builder
	for i, l := range lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(formatLogLine(l))
	}
	return b.String()
}

// maybeRefreshLogs keeps collecting while the feature is on, even if the
// Tasks tab is showing.
func (a *app) maybeRefreshLogs() {
	st := &a.logs
	if !st.enabled || st.loading || st.id == "" {
		return
	}
	if st.fetched.IsZero() && st.appID == "" {
		return
	}
	if time.Since(st.fetched) >= logsRefresh || (st.fetched.IsZero() && st.appID != "") {
		if st.follow {
			a.refreshLogContext()
		}
		a.fetchLogs()
	}
}

// syncLogsToSelection stops a follow when the phone goes away, and
// follows the newly selected phone when the log view is already showing.
func (a *app) syncLogsToSelection() {
	if !a.logs.enabled {
		return
	}
	d := a.device(a.sel)
	if d == nil || d.Status == gateway.DeviceOffline {
		a.stopLogs()
		return
	}
	if d.Info.ID == a.logs.id {
		return
	}
	if a.logs.show && a.logsSupported(*d) {
		a.startLogs(*d)
		return
	}
	a.stopLogs()
}

func (a *app) closeLogs() { a.stopLogs() }

func (a *app) logsDialog(c *mg.Context) {
	// Runtime logs live in the Tasks pane now.
}

func (a *app) logsPanel(c *mg.Context) {
	st := &a.logs
	p := pal(c)
	a.logsAppControls(c)
	mg.Row(c).Gap(8).AlignItems(mg.Center).Wrap().Children(func() {
		native := btnOpt{small: true}
		front := btnOpt{small: true}
		if st.source.Normalize() != driver.LogSourceFrontend {
			native.kind = btnPrimary
		} else {
			front.kind = btnPrimary
		}
		if button(c.Key("log-source-native"), locales.PhoneRuntimeLogsNative(), native).Clicked() {
			if st.source.Normalize() != driver.LogSourceNative {
				st.source = driver.LogSourceNative
				a.fetchLogs()
			}
		}
		if button(c.Key("log-source-frontend"), locales.PhoneRuntimeLogsFrontend(), front).Clicked() {
			if st.source.Normalize() != driver.LogSourceFrontend {
				st.source = driver.LogSourceFrontend
				a.fetchLogs()
			}
		}
	})
	mg.Row(c).Gap(8).AlignItems(mg.Center).Wrap().Children(func() {
		follow := btnOpt{small: true}
		if st.follow {
			follow.kind = btnPrimary
		}
		if button(c.Key("log-follow"), locales.PhoneRuntimeLogsFollow(), follow).Clicked() {
			st.follow = !st.follow
			a.startLogCapture(st.id, driver.App{ID: st.appID, Name: st.appName}, st.follow)
			if st.follow {
				a.refreshLogContext()
			}
		}
		opt := btnOpt{small: true}
		if st.filterOpen {
			opt.kind = btnPrimary
		}
		if button(c.Key("log-filter-toggle"), locales.PhoneRuntimeLogsFilter(), opt).Clicked() {
			st.filterOpen = !st.filterOpen
		}
		if button(c.Key("log-open-folder"), locales.PhoneRuntimeLogsOpenFolder(), btnOpt{small: true}).Clicked() {
			a.openLogFolder()
		}
	})
	if st.filterOpen {
		mg.Row(c).Gap(8).AlignItems(mg.Center).Wrap().Children(func() {
			mg.TextInput(c.Key("log-filter"), &st.filter).Placeholder(locales.PhoneRuntimeLogsFilterPlaceholder()).
				Label(locales.PhoneRuntimeLogsFilter()).Grow(1).MinWidth(0)
			for _, lv := range []struct {
				key   string
				level driver.LogLevel
				label string
			}{
				{"all", "", locales.PhoneRuntimeLogsLevelAll()},
				{"info", driver.LevelInfo, locales.PhoneRuntimeLogsLevelInfo()},
				{"warn", driver.LevelWarn, locales.PhoneRuntimeLogsLevelWarn()},
				{"error", driver.LevelError, locales.PhoneRuntimeLogsLevelError()},
			} {
				lv := lv
				opt := btnOpt{small: true}
				if st.level == lv.level {
					opt.kind = btnPrimary
				}
				if button(c.Key("log-level-"+lv.key), lv.label, opt).Clicked() {
					st.level = lv.level
				}
			}
		})
	}
	if meta := st.appMeta(); meta != "" {
		mg.Text(c, meta).FontSize(fsCaption).TextColor(p.ink3)
	}
	lines := st.shown()
	body := locales.PhoneRuntimeLogsEmpty()
	if st.appID == "" && !st.loading {
		body = locales.PhoneRuntimeLogsNoApp()
	}
	if st.source.Normalize() == driver.LogSourceFrontend && len(lines) == 0 && st.appID != "" && !st.loading && st.err == "" {
		body = frontendEmptyText(st.frontSt)
	}
	if st.loading && len(st.lines) == 0 && st.err == "" {
		body = locales.PhoneRuntimeLogsLoading()
	}
	if len(lines) > 0 {
		body = formatLogLines(lines)
	}
	mg.Scroll(c).MaxHeight(360).Padding(10, 12).Radius(8).Background(p.bg2).Border(1, p.line).Children(func() {
		mg.Text(c, body).Font("monospace").FontSize(12).Selectable()
	})
	if st.dropped > 0 {
		mg.Text(c, locales.PhoneRuntimeLogsDropped(st.dropped)).FontSize(fsCaption).TextColor(p.ink3)
	}
	if st.err != "" {
		mg.Text(c, st.err).FontSize(fsSmall).TextColor(p.red).Role(mg.RoleStatus)
	}
	if st.loading && len(st.lines) == 0 {
		spinner(c)
	}
}

func (a *app) logsAppControls(c *mg.Context) {
	st := &a.logs
	labels, ids := st.appSelectOptions()
	if len(labels) == 0 {
		mg.Text(c, locales.PhoneRuntimeLogsSelectApp()).FontSize(fsSmall)
		return
	}
	cur := st.appSelectLabel()
	if mg.Select(c.Key("log-app"), &cur, labels).Label(locales.PhoneRuntimeLogsSelectApp()).Changed() {
		for i, lab := range labels {
			if lab == cur {
				a.selectLogApp(ids[i], nameOfLogApp(st, ids[i], lab), 0, false)
				a.fetchLogs()
				break
			}
		}
	}
}

func nameOfLogApp(st *logsState, id, label string) string {
	if st.appID == id && st.appName != "" {
		return st.appName
	}
	for _, a := range st.apps {
		if a.ID == id {
			return nonEmpty(a.Name, a.ID)
		}
	}
	if st.frontID == id {
		return nonEmpty(st.frontName, id)
	}
	return nonEmpty(label, id)
}

func (st *logsState) appSelectOptions() (labels, ids []string) {
	seen := map[string]bool{}
	add := func(id, name string) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		label := nonEmpty(name, id)
		if id == st.frontID && st.frontID != "" {
			label = locales.PhoneRuntimeLogsCurrent(nonEmpty(name, id))
		}
		labels = append(labels, label)
		ids = append(ids, id)
	}
	add(st.appID, st.appName)
	add(st.frontID, st.frontName)
	for _, a := range st.apps {
		add(a.ID, nonEmpty(a.Name, a.ID))
	}
	return labels, ids
}

func (st *logsState) appSelectLabel() string {
	labels, ids := st.appSelectOptions()
	for i, id := range ids {
		if id == st.appID {
			return labels[i]
		}
	}
	return nonEmpty(st.appName, st.appID)
}

func (st *logsState) appMeta() string {
	if st.appID == "" {
		return ""
	}
	name := nonEmpty(st.appName, st.appID)
	if st.pid > 0 {
		return locales.PhoneRuntimeLogsAppMetaPid(name, st.appID, st.pid)
	}
	return locales.PhoneRuntimeLogsAppMeta(name, st.appID)
}

func frontendEmptyText(st driver.FrontendStatus) string {
	switch st.Reason {
	case driver.FrontendNeedDebugging:
		return locales.PhoneRuntimeLogsFrontendNeedDebugging()
	case driver.FrontendNeedWebInspector:
		return locales.PhoneRuntimeLogsFrontendNeedWebInspector()
	case driver.FrontendNeedInspectable:
		return locales.PhoneRuntimeLogsFrontendNeedInspectable()
	case driver.FrontendNoWebView:
		return locales.PhoneRuntimeLogsFrontendNoWebView()
	case driver.FrontendUnsupported:
		return locales.PhoneRuntimeLogsFrontendUnsupported()
	}
	return locales.PhoneRuntimeLogsFrontendEmpty()
}

func (a *app) openLogFolder() {
	st := &a.logs
	if remotepinky.IsRemote(st.id) {
		a.toasts = append(a.toasts, locales.PhoneRuntimeLogsStoredRemote())
		return
	}
	dir := st.dir
	if dir == "" {
		if c, ok := a.api.(appLogCapturer); ok && st.id != "" && st.appID != "" {
			dir = c.AppLogDir(st.id, st.appID)
		}
	}
	if dir == "" {
		a.toasts = append(a.toasts, locales.PhoneRuntimeLogsEmpty())
		return
	}
	_ = os.MkdirAll(dir, 0o700)
	if a.reveal != nil {
		a.reveal(dir)
		return
	}
	a.toasts = append(a.toasts, dir)
}
