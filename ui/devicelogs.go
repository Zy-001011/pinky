package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	mg "github.com/egoist/mygo/ui"

	"github.com/DIYgod/pinky/cmd/pinky/locales"
	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/gateway"
	"github.com/DIYgod/pinky/internal/remotepinky"
	"github.com/DIYgod/pinky/internal/secret"
)

// A phone's app log, for the person: one selected app's process lines
// (native by default, or that app's WebView / JS console), including a
// phone held by another Pinky over Remote agents. Agents do not get this
// view. Values that look like passwords or tokens are hidden before a
// line is shown, copied or saved.

type appRuntimeLogger interface {
	AppRuntimeLogs(ctx context.Context, deviceID string, q driver.LogQuery) (driver.LogResult, error)
}

type deviceAppLister interface {
	DeviceApps(ctx context.Context, deviceID string) ([]gateway.InstalledApp, error)
}

type foregroundAppReader interface {
	ForegroundApp(ctx context.Context, deviceID string) (gateway.FrontApp, error)
}

type runtimeLogStopper interface {
	StopRuntimeLogs(deviceID string)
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
	paused     bool
	since      time.Time // after Clear, only newer lines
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
		live:       d.Info.Platform == driver.IOS,
	}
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
		go a.stopRemoteLogs(remote)
		return
	}
	if s, ok := a.api.(runtimeLogStopper); ok {
		s.StopRuntimeLogs(id)
	}
}

func (a *app) stopRemoteLogs(remoteID string) {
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
	_ = remotepinky.StopLogs(ctx, a.settings.RemotePinkyURL, token, remoteID, nil)
}

// openLogs is the ⋯ menu entry: it opens the log pane, not a dialog.
func (a *app) openLogs(d gateway.DeviceView) {
	a.showLogPanel(d)
}

func (a *app) fetchLogs() {
	st := &a.logs
	if !st.enabled || st.id == "" || st.paused {
		return
	}
	if st.appID == "" {
		// Still waiting for the app in front, or the person has not picked.
		st.loading = false
		return
	}
	st.loading = true
	st.err = ""
	st.emptyHint = ""
	st.seq++
	seq := st.seq
	id, appID, since := st.id, st.appID, st.since
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
		defer cancel()
		res, err := a.readLogs(ctx, id, appID, since)
		a.post(func() {
			if !a.logs.enabled || a.logs.id != id || a.logs.appID != appID || a.logs.seq != seq {
				return
			}
			a.logs.loading = false
			a.logs.fetched = time.Now()
			if err != nil {
				a.logs.err = locales.PhoneRuntimeLogsUnsupported(err.Error())
				return
			}
			for i := range res.Lines {
				res.Lines[i].Text = driver.RedactLogText(res.Lines[i].Text)
				res.Lines[i].Tag = driver.RedactLogText(res.Lines[i].Tag)
			}
			a.logs.lines = res.Lines
			a.logs.dropped = res.Dropped
			a.logs.live = res.Live || a.logs.platform == driver.IOS
			if a.logs.pid == 0 {
				a.logs.pid = lastLogPID(res.Lines)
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

func (a *app) readLogs(ctx context.Context, id, appID string, since time.Time) (driver.LogResult, error) {
	q := driver.LogQuery{App: driver.App{ID: appID, Name: a.logs.appName}, Since: since, Max: 2000}
	if remote, ok := remotepinky.DecodeID(id); ok {
		store := a.secrets()
		if !secret.Supported(store) {
			return driver.LogResult{}, fmt.Errorf("%s", locales.PhoneRuntimeLogsNone())
		}
		token, err := secret.Get(ctx, store, secret.RemotePinkyTokenAccount)
		if err != nil {
			return driver.LogResult{}, err
		}
		return remotepinky.Logs(ctx, a.settings.RemotePinkyURL, token, remote, remotepinky.LogQuery{App: appID}, nil)
	}
	lg, ok := a.api.(appRuntimeLogger)
	if !ok {
		return driver.LogResult{}, fmt.Errorf("%s", locales.PhoneRuntimeLogsNone())
	}
	return lg.AppRuntimeLogs(ctx, id, q)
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
		a.logs.since = time.Time{}
		a.logs.fetched = time.Time{}
		a.logs.err = ""
		a.logs.emptyHint = ""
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
	if !st.enabled || st.loading || st.id == "" || st.paused {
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

// closeLogs kept the old dialog's name for callers that turn the feature
// off. The pane is not a dialog.
func (a *app) closeLogs() { a.stopLogs() }

func (a *app) logsDialog(c *mg.Context) {
	// Runtime logs live in the Tasks pane now.
}

func (a *app) copyShownLogs(c *mg.Context) {
	lines := a.logs.shown()
	if len(lines) == 0 {
		a.toasts = append(a.toasts, locales.PhoneRuntimeLogsEmpty())
		return
	}
	c.WriteClipboard(formatLogLines(lines))
	a.toasts = append(a.toasts, locales.PhoneRuntimeLogsCopied())
}

func (a *app) clearShownLogs() {
	st := &a.logs
	st.lines = nil
	st.dropped = 0
	st.since = time.Now()
	st.err = ""
	st.emptyHint = ""
}

func (a *app) logsPanel(c *mg.Context) {
	st := &a.logs
	p := pal(c)
	if st.live {
		mg.Text(c, locales.PhoneRuntimeLogsLive()).FontSize(fsSmall).TextColor(p.ink2).LineHeight(1.4)
	}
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
			st.source = driver.LogSourceNative
		}
		if button(c.Key("log-source-frontend"), locales.PhoneRuntimeLogsFrontend(), front).Clicked() {
			st.source = driver.LogSourceFrontend
		}
	})
	mg.Row(c).Gap(8).AlignItems(mg.Center).Wrap().Children(func() {
		follow := btnOpt{small: true}
		if st.follow {
			follow.kind = btnPrimary
		}
		if button(c.Key("log-follow"), locales.PhoneRuntimeLogsFollow(), follow).Clicked() {
			st.follow = !st.follow
			if st.follow {
				a.refreshLogContext()
			}
		}
		pauseLabel := locales.PhoneRuntimeLogsPause()
		if st.paused {
			pauseLabel = locales.PhoneRuntimeLogsResume()
		}
		if button(c.Key("log-pause"), pauseLabel, btnOpt{small: true}).Clicked() {
			st.paused = !st.paused
			if !st.paused {
				a.fetchLogs()
			}
		}
		if button(c.Key("log-clear"), locales.PhoneRuntimeLogsClear(), btnOpt{small: true}).Clicked() {
			a.clearShownLogs()
		}
		opt := btnOpt{small: true}
		if st.filterOpen {
			opt.kind = btnPrimary
		}
		if button(c.Key("log-filter-toggle"), locales.PhoneRuntimeLogsFilter(), opt).Clicked() {
			st.filterOpen = !st.filterOpen
		}
		if button(c.Key("log-copy"), locales.PhoneRuntimeLogsCopy(), btnOpt{small: true}).Clicked() {
			a.copyShownLogs(c)
		}
		if button(c.Key("log-save"), locales.PhoneRuntimeLogsSave(), btnOpt{small: true}).Clicked() {
			a.saveLogs(st.shown())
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
		body = locales.PhoneRuntimeLogsFrontendEmpty()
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
	if st.loading {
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

// saveLogs writes the lines the pane is showing, already filtered, to
// the Desktop (or the home folder). The text has had secrets that look
// like passwords or tokens hidden.
func (a *app) saveLogs(lines []driver.LogLine) {
	st := &a.logs
	if len(lines) == 0 {
		a.toasts = append(a.toasts, locales.PhoneRuntimeLogsEmpty())
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Pinky app log\n# %s\n# %s %s\n# %s\n", st.name, nonEmpty(st.appName, st.appID), st.appID, time.Now().Format(time.RFC3339))
	for _, l := range lines {
		b.WriteString(formatLogLine(l))
		b.WriteByte('\n')
	}
	text := b.String()
	name := st.name
	if st.appName != "" {
		name = st.name + " " + st.appName
	}
	go func() {
		dir, err := a.exportTo()
		if err != nil || dir == "" {
			reason := ""
			if err != nil {
				reason = err.Error()
			}
			a.post(func() { a.toasts = append(a.toasts, locales.PhoneRuntimeLogsSaveFailed(reason)) })
			return
		}
		now := time.Now()
		path := filepath.Join(dir, locales.PhoneRuntimeLogsFile(name, now.Format("2006-01-02"), now.Format("15.04.05"))+".log")
		err = os.WriteFile(path, []byte(text), 0o644)
		a.post(func() {
			if err != nil {
				a.toasts = append(a.toasts, locales.PhoneRuntimeLogsSaveFailed(err.Error()))
				return
			}
			a.toasts = append(a.toasts, locales.PhoneRuntimeLogsSaved(filepath.Base(path)))
			if a.reveal != nil {
				a.reveal(path)
			}
		})
	}()
}
