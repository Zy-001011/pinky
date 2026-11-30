# App logs in the Tasks pane

The person can read one connected phone app's log from Pinky. This is not the phone's whole system log. Agents still use `phone_logs` for one app's own lines, with the same permission as before (`docs/notes/app-logs.md`).

## What the person gets

The right-hand pane that holds **Tasks** has a **Logs** tab next to it (and ⋯ under the mirror still opens that tab). The log fills the same region as the task list.

**Select app** chooses which app is shown. After an app is chosen, only that app's lines appear. The selector defaults to the app in front when Pinky can name it, and **Follow current** keeps it there until the person picks another app. **Native** (the default, 原生) is that app's process log. **Frontend** (前端) keeps only that same app's WebView / JavaScript console lines, when they already appear in the process log. Pinky does not invent a frontend stream, and it does not attach Chrome DevTools or Safari Web Inspector.

**Filter** shows the search field and the level chips (All, Info, Warnings, Errors). **Copy** puts every line that passes the current filter (and Native/Frontend) on the clipboard, including lines scrolled out of view. **Save** writes the same lines to the Desktop. **Clear** empties the buffer; new lines still arrive after that moment. **Pause** stops appending until **Resume**. The line under the controls names the package or bundle id and, when known, the current pid.

A switch of the tab back to **Tasks** only hides the view. Pinky keeps following the selected app and appending lines, up to the existing cap (2000). Opening **Logs** again does not reload from scratch; lines that arrived while the view was hidden are still there. Switching Native ↔ Frontend only changes the filter of that buffer; it does not drop or reload it. The follow stops when the person turns logs off, or when the phone or its session goes away.

Values that look like a password, token or key (`password=`, `token:`, `Bearer …`) are replaced with `[redacted]` before a line is shown, copied or saved. That is a filter, not a promise that a line holds no secret. Pinky does not write the lines into its own log.

## Where the lines come from

The gateway's `AppRuntimeLogs` calls the driver's `AppLogs` (the same per-app reader as `phone_logs`). It does not go through the agent's approval or scope. On another computer, **Settings › Agents › Pinky on another computer** reads the same log over the existing Remote agents HTTP server (`GET /logs?device=&app=&source=`, next to `/mcp`, `/phones` and `/mirror/ws`). `GET /apps?device=` lists that phone's apps and the app in front. The agent token is required; there is no new unauthenticated port. `DELETE /logs?device=` only ends a leftover whole-phone syslog follow; it does not call `StopAppLogs`, so an agent's `phone_logs` follower on that phone is left alone.

| Phone | Native (default) | Frontend | Limit |
| --- | --- | --- | --- |
| Android, from the computer (including Windows) | `logcat` for the app's uid (`--uid`, or a full dump filtered by uid on older Android), same reader as `phone_logs`. A process restart keeps the same uid, so the follow continues; the pane shows the current pid when `pidof` can tell. | The same uid-scoped dump, keeping Chromium / WebView `CONSOLE(...)` messages, `CordovaLog`, and a few well-known JS console tags. Ordinary chromium renderer noise is left out. Isolated WebView processes with a different uid may be missed. | The buffers are a few MB. Pinky keeps the newest 2000 lines of a read. |
| iPhone, CoreDevice or Pinky on the iPhone (including from a Mac, and from Windows through that Mac's Remote agents) | Process-filtered os_trace streams of the app's bundle (`internal/driver/ios/logs.go`), not the whole-device `syslog_relay`. | The same process log, keeping JavaScriptCore, a WebKit Console category, Cordova's logger, or a `CONSOLE(...)` message. `console.log` often goes only to Safari Web Inspector, which Pinky does not attach. | The phone keeps no older log a computer can read. Lines start when logs are turned on for that app, and stop when logs are turned off or the phone's session closes. The in-memory buffer keeps the newest 2000 lines. The app in front is known when Pinky has recently observed the screen; otherwise the person picks from the list. |
| iOS Simulator | Nothing | Nothing | The pane says a Simulator's logs stay on the Mac. |
| Pinky running on the Android phone itself (`internal/driver/android/local`) | Nothing | Nothing | That driver has no logcat. The tab stays disabled. |

The same limit holds on a Mac, Windows and Linux: Android needs adb, an iPhone needs the lockdown connection the driver already has (cable or Wi-Fi). Pinky does not add a Windows-only or Mac-only log path.

## Tests

`internal/driver/logsource_test.go` (frontend vs native line detection), `internal/gateway/runtimelog_test.go` (only the selected app, frontend filter, redaction), `internal/mcp/logs_test.go` (GET /logs needs the agent token; an app in front is used when `app` is omitted), `internal/remotepinky/logs_test.go` (the client sends `app` and `source`), `ui/devicelogs_test.go` (the pane on an Android phone defaults to Native, only the selected app's lines appear, switching Frontend/Native changes the filter without reloading, hide-then-show keeps lines and does not stop the follow, Copy uses the filtered full buffer).
