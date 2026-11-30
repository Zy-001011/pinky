# Device runtime logs

The person can read a connected phone's recent runtime log from Pinky. Agents cannot: `phone_logs` stays one app's own lines, with the same permission as before (`docs/notes/app-logs.md`). The tool's description says the phone's whole log is not available to an agent.

## What the person gets

The right-hand pane that holds **Tasks** has a **Logs** tab next to it (and ⋯ under the mirror still opens that tab). The log fills the same region as the task list. **Filter** shows the search field and the level chips (All, Info, Warnings, Errors). **Copy** puts every line that passes the current filter on the clipboard, including lines scrolled out of view — the full filtered buffer, not only the viewport.

A switch of the tab back to **Tasks** only hides the view. Pinky keeps following the phone and appending lines, up to the existing cap (2000). Opening **Logs** again does not reload from scratch; lines that arrived while the view was hidden are still there. The follow stops when the person turns logs off, or when the phone or its session goes away. This is different from the earlier Runtime logs dialog, which stopped an iPhone's `syslog_relay` when the dialog closed.

Values that look like a password, token or key (`password=`, `token:`, `Bearer …`) are replaced with `[redacted]` before a line is shown, copied or saved. That is a filter, not a promise that a line holds no secret. Pinky does not write the lines into its own log.

## Where the lines come from

The gateway's `RuntimeLogs` calls the driver the phone already uses. It does not open a second channel. On another computer, **Settings › Agents › Pinky on another computer** reads the same log over the existing Remote agents HTTP server (`GET /logs?device=`, next to `/mcp`, `/phones` and `/mirror/ws`). The agent token is required; there is no new unauthenticated port. `DELETE /logs?device=` ends that follow.

| Phone | What Pinky reads | Limit |
| --- | --- | --- |
| Android, from the computer (including Windows) | `logcat -d` of the main, system and crash buffers, every uid, through the same reader as an app's logs (`internal/driver/android/logs.go`) | The buffers are a few MB. Pinky keeps the newest 2000 lines of a read. Companion lines are in that log, under their tags. |
| iPhone, CoreDevice or Pinky on the iPhone (including from a Mac, and from Windows through that Mac's Remote agents) | `syslog_relay`, which the driver already uses (`internal/driver/ios/runtimelog.go`) | The phone keeps no older log a computer can read. Lines start when logs are turned on, and stop when logs are turned off or the phone's session closes. The in-memory buffer keeps the newest 2000 lines. |
| iOS Simulator | Nothing | The pane says a Simulator's logs stay on the Mac. |
| Pinky running on the Android phone itself (`internal/driver/android/local`) | Nothing | That driver has no logcat. The tab stays disabled. |

The same limit holds on a Mac, Windows and Linux: Android needs adb, an iPhone needs the lockdown connection the driver already has (cable or Wi-Fi). Pinky does not add a Windows-only or Mac-only log path.

## Tests

`internal/driver/android/logs_test.go` (a dump keeps every uid, an app read does not), `internal/driver/ios/runtimelog_test.go` (a syslog line and the filter), `internal/driver/redact_test.go`, `internal/gateway/runtimelog_test.go` (the gateway hides a password; the lines are not given to a missing phone), `internal/mcp/logs_test.go` (GET /logs needs the agent token; a remote client reads an iPhone log with it and cannot without it), `ui/devicelogs_test.go` (the pane on an Android phone, hide-then-show keeps lines and does not stop the follow, Copy uses the filtered full buffer).
