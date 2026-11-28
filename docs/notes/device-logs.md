# Device runtime logs

The person can read a connected phone's recent runtime log from Pinky. Agents cannot: `phone_logs` stays one app's own lines, with the same permission as before (`docs/notes/app-logs.md`). The tool's description says the phone's whole log is not available to an agent.

## What the person gets

⋯ under the mirror › **Runtime logs**, for a phone whose driver implements `driver.RuntimeLogger` (`Features.Logs`). Offline phones hide the item. A phone that is online but whose driver cannot read a log shows the item disabled.

The dialog shows the newest lines, oldest first within what fits. **Refresh** reads again, and the dialog also reads again every few seconds while it is open. **Filter** keeps lines whose tag or text contains the words, ignoring case. **All**, **Info**, **Warnings** and **Errors** keep that level or a more severe one. **Save** writes the lines on screen to a `.log` file on the Desktop (or the home folder), the same place as a screenshot.

Values that look like a password, token or key (`password=`, `token:`, `Bearer …`) are replaced with `[redacted]` before a line is shown or saved. That is a filter, not a promise that a line holds no secret. Pinky does not write the lines into its own log.

## Where the lines come from

The gateway's `RuntimeLogs` calls the driver the phone already uses. It does not open a second channel.

| Phone | What Pinky reads | Limit |
| --- | --- | --- |
| Android, from the computer | `logcat -d` of the main, system and crash buffers, every uid, through the same reader as an app's logs (`internal/driver/android/logs.go`) | The buffers are a few MB. Pinky keeps the newest 2000 lines of a read. Companion lines are in that log, under their tags. |
| iPhone, CoreDevice or Pinky on the iPhone | `syslog_relay`, which the driver already uses (`internal/driver/ios/runtimelog.go`) | The phone keeps no older log a computer can read. Lines start when Runtime logs is opened, and stop when the phone's session closes. The dialog says so. The in-memory buffer keeps the newest 2000 lines. |
| iOS Simulator | Nothing | The dialog says a Simulator's logs stay on the Mac. |
| Pinky running on the Android phone itself (`internal/driver/android/local`) | Nothing | That driver has no logcat. The item stays disabled. |

The same limit holds on a Mac, Windows and Linux: Android needs adb, an iPhone needs the lockdown connection the driver already has (cable or Wi-Fi). Pinky does not add a Windows-only or Mac-only log path.

## Tests

`internal/driver/android/logs_test.go` (a dump keeps every uid, an app read does not), `internal/driver/ios/runtimelog_test.go` (a syslog line and the filter), `internal/driver/redact_test.go`, `internal/gateway/runtimelog_test.go` (the gateway hides a password; the lines are not given to a missing phone), `ui/devicelogs_test.go` (the dialog, the level filter, the saved file).
