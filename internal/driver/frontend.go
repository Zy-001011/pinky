package driver

import "context"

// FrontendStatus is whether a real WebView / JavaScript console source
// could be attached for the selected app, and why not when it could not.
// Reason is a stable code the UI translates; it is not a fake log line.
type FrontendStatus struct {
	Available bool
	Reason    string
}

// Why a frontend console is missing.
const (
	FrontendNoWebView        = "no_webview"
	FrontendNeedDebugging    = "need_debugging"
	FrontendNeedWebInspector = "need_web_inspector"
	FrontendNeedInspectable  = "need_inspectable"
	FrontendUnsupported      = "unsupported"
)

// FrontendConsole is a real JS / WebView console, not a filter of the
// app's process log. WatchFrontendConsole attaches and calls emit for
// each new console line until ctx is done. When no inspectable WebView
// is there, it returns a status with Available false and a Reason, and
// does not invent lines.
type FrontendConsole interface {
	WatchFrontendConsole(ctx context.Context, app App, emit func(LogLine)) (FrontendStatus, error)
}

// PersonLogRefs keeps a person's log follow alive when a task ends and
// calls StopAppLogs (which only ends the agent's own followers).
type PersonLogRefs interface {
	HoldPersonLogs(appID string)
	ReleasePersonLogs(appID string)
	HasPersonLogs() bool
}

// AgentLogRefs marks an app the current task is reading through
// phone_logs, so StopAppLogs can leave a person's follow of the same app
// running.
type AgentLogRefs interface {
	HoldAgentLogs(appID string)
}
