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

// A phone's runtime log, for the person: the same lines the driver already
// reads (Android logcat, an iPhone's syslog), including a phone held by
// another Pinky over Remote agents. Agents do not get this view. Values
// that look like passwords or tokens are hidden before a line is shown,
// copied or saved.

// runtimeLogger is the gateway's RuntimeLogs.
type runtimeLogger interface {
	RuntimeLogs(ctx context.Context, deviceID string, q driver.LogQuery) (driver.LogResult, error)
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
	lines      []driver.LogLine
	dropped    int
	live       bool
	loading    bool
	fetched    time.Time
	err        string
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
// is stopped first.
func (a *app) startLogs(d gateway.DeviceView) {
	if a.logs.enabled && a.logs.id != "" && a.logs.id != d.Info.ID {
		a.stopLogFollow(a.logs.id)
	}
	a.logs.enabled = true
	a.logs.id = d.Info.ID
	a.logs.name = d.Info.Name
	a.logs.platform = d.Info.Platform
	a.logs.err = ""
	a.logs.lines = nil
	a.logs.dropped = 0
	a.logs.live = d.Info.Platform == driver.IOS
	a.logs.fetched = time.Time{}
	a.fetchLogs()
}

// stopLogs turns the feature off: the follow ends, the view hides, and
// the buffer is dropped.
func (a *app) stopLogs() {
	if a.logs.id != "" && a.logs.enabled {
		a.stopLogFollow(a.logs.id)
	}
	filter, level, filterOpen := a.logs.filter, a.logs.level, a.logs.filterOpen
	a.logs = logsState{filter: filter, level: level, filterOpen: filterOpen}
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
	if !st.enabled || st.id == "" {
		return
	}
	st.loading = true
	st.err = ""
	st.seq++
	seq := st.seq
	id := st.id
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
		defer cancel()
		res, err := a.readLogs(ctx, id)
		a.post(func() {
			if !a.logs.enabled || a.logs.id != id || a.logs.seq != seq {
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
		})
	}()
}

func (a *app) readLogs(ctx context.Context, id string) (driver.LogResult, error) {
	if remote, ok := remotepinky.DecodeID(id); ok {
		store := a.secrets()
		if !secret.Supported(store) {
			return driver.LogResult{}, fmt.Errorf("%s", locales.PhoneRuntimeLogsNone())
		}
		token, err := secret.Get(ctx, store, secret.RemotePinkyTokenAccount)
		if err != nil {
			return driver.LogResult{}, err
		}
		return remotepinky.Logs(ctx, a.settings.RemotePinkyURL, token, remote, nil)
	}
	lg, ok := a.api.(runtimeLogger)
	if !ok {
		return driver.LogResult{}, fmt.Errorf("%s", locales.PhoneRuntimeLogsNone())
	}
	return lg.RuntimeLogs(ctx, id, driver.LogQuery{Max: 2000})
}

func (st *logsState) shown() []driver.LogLine {
	q := driver.LogQuery{Filter: strings.TrimSpace(st.filter), Level: st.level}
	var out []driver.LogLine
	for _, l := range st.lines {
		if q.Keep(l) {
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
	if !st.enabled || st.loading || st.id == "" || st.fetched.IsZero() {
		return
	}
	if time.Since(st.fetched) >= logsRefresh {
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

func (a *app) logsPanel(c *mg.Context) {
	st := &a.logs
	p := pal(c)
	if st.live {
		mg.Text(c, locales.PhoneRuntimeLogsLive()).FontSize(fsSmall).TextColor(p.ink2).LineHeight(1.4)
	}
	mg.Row(c).Gap(8).AlignItems(mg.Center).Wrap().Children(func() {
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
	lines := st.shown()
	body := locales.PhoneRuntimeLogsEmpty()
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
	fmt.Fprintf(&b, "# Pinky runtime log\n# %s\n# %s\n", st.name, time.Now().Format(time.RFC3339))
	for _, l := range lines {
		b.WriteString(formatLogLine(l))
		b.WriteByte('\n')
	}
	text := b.String()
	name := st.name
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
