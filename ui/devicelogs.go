package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	mg "github.com/egoist/mygo/ui"

	"github.com/DIYgod/pinky/cmd/pinky/locales"
	"github.com/DIYgod/pinky/internal/applogstore"
	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/gateway"
	"github.com/DIYgod/pinky/internal/remotepinky"
	"github.com/DIYgod/pinky/internal/secret"
)

// A phone's app log, for the person: one selected app's native process
// lines (the default) or its WebView / JS console, including a phone
// held by another Pinky over Remote agents. Lines are written to files
// in Pinky's data folder only while an AI-agent task is running (the
// phone has left 空闲 / Idle) and kept for three days. Opening this
// pane, or a file, does not start collection. The pane does not tail
// those files; it only lets the person pick an app and open today's
// file or the app's folder. Agents do not get this view. Values that
// look like passwords or tokens are hidden before a line is written.

type appLogCapturer interface {
	StartAppLogCapture(ctx context.Context, deviceID string, app driver.App, follow bool) error
	StopAppLogCapture(deviceID string)
	AppLogDir(deviceID, appID string) string
	AppLogFile(deviceID, appID string, source driver.LogSource) string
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
	enabled   bool
	show      bool
	id        string
	name      string
	platform  driver.Platform
	source    driver.LogSource // native is the default
	appID     string
	appName   string
	pid       int
	follow    bool // follow the app in front; off once the person picks one
	apps      []gateway.InstalledApp
	frontID   string
	frontName string
	err       string
	dir       string
	fetched   time.Time // last follow-current context refresh
}

// logsRefresh is how often a collecting pane refreshes the app in front.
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
	if a.logs.follow {
		a.refreshLogContext()
	}
}

// hideLogView switches back to the Tasks list without stopping the
// follow or deleting the files.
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
	source := a.logs.source.Normalize()
	a.logs = logsState{
		enabled:  true,
		show:     a.logs.show,
		source:   source,
		follow:   true,
		id:       d.Info.ID,
		name:     d.Info.Name,
		platform: d.Info.Platform,
	}
	a.startLogCapture(d.Info.ID, driver.App{}, true)
	a.refreshLogContext()
}

// stopLogs turns the feature off: the follow ends and the view hides.
// Files already written are kept.
func (a *app) stopLogs() {
	if a.logs.id != "" && a.logs.enabled {
		a.stopLogFollow(a.logs.id)
	}
	source := a.logs.source
	a.logs = logsState{source: source}
}

func (a *app) deviceHasAgentTask(id string) bool {
	d := a.device(id)
	return d != nil && d.TaskID != ""
}

func (a *app) stopLogFollow(id string) {
	if id == "" {
		return
	}
	// The gateway (or the Pinky that holds the phone) stops capture
	// when the task ends. The person closing the pane must not cut
	// it off mid-task.
	if a.deviceHasAgentTask(id) {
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
	if id == "" || !a.deviceHasAgentTask(id) {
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
			a.logs.fetched = time.Now()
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
				return
			}
			if a.logs.follow && front.ID != "" && front.ID != a.logs.appID {
				a.selectLogApp(front.ID, nonEmpty(front.Name, front.ID), pid, true)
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
		a.logs.err = ""
		a.logs.dir = ""
		a.startLogCapture(a.logs.id, driver.App{ID: id, Name: name}, follow)
	}
}

// maybeRefreshLogs keeps the app-in-front list current while the feature
// is on, even if the Tasks tab is showing. It does not poll or render
// log text.
func (a *app) maybeRefreshLogs() {
	st := &a.logs
	if !st.enabled || st.id == "" {
		return
	}
	if !st.follow {
		return
	}
	if st.fetched.IsZero() || time.Since(st.fetched) >= logsRefresh {
		a.refreshLogContext()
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
			a.startLogCapture(st.id, driver.App{ID: st.appID, Name: st.appName}, st.follow)
			if st.follow {
				a.refreshLogContext()
			}
		}
		if button(c.Key("log-open-file"), locales.PhoneRuntimeLogsOpenFile(), btnOpt{small: true}).Clicked() {
			a.openLogFile()
		}
		if button(c.Key("log-open-folder"), locales.PhoneRuntimeLogsOpenFolder(), btnOpt{small: true}).Clicked() {
			a.openLogFolder()
		}
	})
	if meta := st.appMeta(); meta != "" {
		mg.Text(c, meta).FontSize(fsCaption).TextColor(p.ink3)
	}
	if st.appID == "" {
		mg.Text(c, locales.PhoneRuntimeLogsNoApp()).FontSize(fsSmall).TextColor(p.ink3)
	}
	if !a.deviceHasAgentTask(st.id) {
		mg.Text(c, locales.PhoneRuntimeLogsIdleOnly()).FontSize(fsCaption).TextColor(p.ink3)
	}
	if st.source.Normalize() == driver.LogSourceFrontend && st.appID != "" {
		mg.Text(c, locales.PhoneRuntimeLogsFrontendEmpty()).FontSize(fsCaption).TextColor(p.ink3)
	}
	if st.err != "" {
		mg.Text(c, st.err).FontSize(fsSmall).TextColor(p.red).Role(mg.RoleStatus)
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

func (a *app) openLogFile() {
	st := &a.logs
	if st.appID == "" {
		a.toasts = append(a.toasts, locales.PhoneRuntimeLogsNoApp())
		return
	}
	if remotepinky.IsRemote(st.id) {
		a.openRemoteLogFile()
		return
	}
	path, dir := a.localLogPaths()
	if dir != "" {
		_ = os.MkdirAll(dir, 0o700)
	}
	if path != "" {
		if _, err := os.Stat(path); err == nil {
			a.openLogPath(path)
			return
		}
	}
	if dir != "" {
		a.revealLogPath(dir)
		a.toasts = append(a.toasts, locales.PhoneRuntimeLogsNoFileYet())
		return
	}
	a.toasts = append(a.toasts, locales.PhoneRuntimeLogsEmpty())
}

func (a *app) openLogFolder() {
	st := &a.logs
	if remotepinky.IsRemote(st.id) {
		a.toasts = append(a.toasts, locales.PhoneRuntimeLogsStoredRemote())
		if dir := remoteLogCopyDir(st.id, st.appID); dir != "" {
			if _, err := os.Stat(dir); err == nil {
				a.revealLogPath(dir)
			}
		}
		return
	}
	_, dir := a.localLogPaths()
	if dir == "" {
		a.toasts = append(a.toasts, locales.PhoneRuntimeLogsEmpty())
		return
	}
	_ = os.MkdirAll(dir, 0o700)
	a.revealLogPath(dir)
}

func (a *app) localLogPaths() (path, dir string) {
	st := &a.logs
	if c, ok := a.api.(appLogCapturer); ok && st.id != "" && st.appID != "" {
		path = c.AppLogFile(st.id, st.appID, st.source)
		dir = c.AppLogDir(st.id, st.appID)
	}
	if dir == "" {
		dir = st.dir
	}
	return path, dir
}

func (a *app) openLogPath(path string) {
	if a.openPath != nil {
		a.openPath(path)
		return
	}
	a.toasts = append(a.toasts, path)
}

func (a *app) revealLogPath(path string) {
	if a.reveal != nil {
		a.reveal(path)
		return
	}
	a.toasts = append(a.toasts, path)
}

func (a *app) openRemoteLogFile() {
	st := &a.logs
	remote, ok := remotepinky.DecodeID(st.id)
	if !ok {
		return
	}
	id, appID, source := st.id, st.appID, st.source
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
		defer cancel()
		store := a.secrets()
		if !secret.Supported(store) {
			a.post(func() { a.toasts = append(a.toasts, locales.PhoneRuntimeLogsNone()) })
			return
		}
		token, err := secret.Get(ctx, store, secret.RemotePinkyTokenAccount)
		if err != nil || token == "" {
			a.post(func() { a.toasts = append(a.toasts, locales.PhoneRuntimeLogsNone()) })
			return
		}
		name, data, err := remotepinky.FetchFile(ctx, a.settings.RemotePinkyURL, token, remote, remotepinky.LogQuery{App: appID, Source: source}, nil)
		a.post(func() {
			if !a.logs.enabled || a.logs.id != id || a.logs.appID != appID {
				return
			}
			if err != nil {
				msg := locales.PhoneRuntimeLogsUnsupported(err.Error())
				a.logs.err = msg
				a.toasts = append(a.toasts, msg)
				return
			}
			local, werr := writeRemoteLogCopy(id, appID, source, name, data)
			if werr != nil {
				msg := locales.PhoneRuntimeLogsUnsupported(werr.Error())
				a.logs.err = msg
				a.toasts = append(a.toasts, msg)
				return
			}
			if len(data) == 0 {
				a.revealLogPath(filepath.Dir(local))
				a.toasts = append(a.toasts, locales.PhoneRuntimeLogsNoFileYet())
				return
			}
			a.openLogPath(local)
			a.toasts = append(a.toasts, locales.PhoneRuntimeLogsOpenedLocalCopy())
		})
	}()
}

func remoteLogCacheRoot() string {
	dir, err := os.UserCacheDir()
	if err != nil || dir == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "Pinky", "app-logs-remote")
}

func remoteLogCopyDir(deviceID, appID string) string {
	if deviceID == "" || appID == "" {
		return ""
	}
	return filepath.Join(remoteLogCacheRoot(), sanitizeLogPath(deviceID), sanitizeLogPath(appID))
}

func writeRemoteLogCopy(deviceID, appID string, source driver.LogSource, name string, data []byte) (string, error) {
	dir := remoteLogCopyDir(deviceID, appID)
	if dir == "" {
		return "", fmt.Errorf("app logs: no app")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if name == "" {
		day := time.Now().Format("2006-01-02")
		src := "native"
		if source.Normalize() == driver.LogSourceFrontend {
			src = "frontend"
		}
		name = src + "-" + day + ".log"
	}
	path := filepath.Join(dir, filepath.Base(name))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return "", err
	}
	return path, nil
}

func sanitizeLogPath(s string) string {
	return applogstore.PathName(s)
}
