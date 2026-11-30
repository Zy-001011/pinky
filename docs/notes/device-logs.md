# App logs in the Tasks pane

The person can read one connected phone app's log from Pinky. This is not the phone's whole system log. Agents still use `phone_logs` for one app's own lines, with the same permission as before (`docs/notes/app-logs.md`).

## What the person gets

The right-hand pane that holds **Tasks** has a **Logs** tab next to it (and ⋯ under the mirror still opens that tab). The log fills the same region as the task list.

**Select app** chooses which app is collected. The selector defaults to the app in front when Pinky can name it, and **Follow current** keeps it there until the person picks another app. **Native** (the default, 原生) is that app's process log. **Frontend** (前端) is that app's WebView / JavaScript console, from a real inspector when one can be attached. **Open file** opens today's file for the selected app and source in the system's default viewer. **Open folder** reveals that app's log folder in Explorer or Finder. The pane does not tail, filter, or list log lines, and does not poll them. There is no Filter, Copy, Save, Clear, or Pause button.

Collection does not depend on an agent task. Once the Logs tab is following an app (or Follow current is on), the gateway keeps writing lines whether or not a task is running, and whether or not the pane is on screen. Ending a task that used `phone_logs` does not stop the person's follow.

Lines are written to files as they arrive, including errors, and kept for 3 days, then deleted. Closing the tab or switching to Tasks does not stop collection or delete the files. If today's file is not there yet, **Open file** still opens (or creates) the app's folder instead of failing silently.

Values that look like a password, token or key (`password=`, `token:`, `Bearer …`) are replaced with `[redacted]` before a line is written. That is a filter, not a promise that a line holds no secret.

## Files and retention

Files live under Pinky's data directory, in `app-logs/<device>/<app>/`:

- macOS: `~/Library/Application Support/Pinky/app-logs/`
- Windows: `%LOCALAPPDATA%\Pinky\app-logs\`
- Linux: `~/.local/share/pinky/app-logs/` (or `$XDG_DATA_HOME/pinky/app-logs/`)

Each source is a daily file, `native-YYYY-MM-DD.log` and `frontend-YYYY-MM-DD.log`. Files older than 3 days, or unused for 3 days, are deleted automatically. Nothing is written to the Desktop or to GrokBot work folders.

On another computer, **Settings › Agents › Pinky on another computer** starts the same capture on the computer that holds the phone (`POST /logs/capture`). Lines are stored there. **Open file** on the remote client downloads today's file (`GET /logs/file?device=&app=&source=`) and opens a local copy; it does not invent a path on the holding computer. **Open folder** on the remote client explains that the originals are on the other computer, and may reveal a local folder of previously downloaded copies. `DELETE /logs/capture?device=` ends the person's follow only; it does not call `StopAppLogs`, so an agent's `phone_logs` follower is left alone.

## Where the lines come from

| Phone | Native (default) | Frontend | Limit |
| --- | --- | --- | --- |
| Android, from the computer (including Windows) | `logcat` for the app's uid (`--uid`, or a full dump filtered by uid on older Android), same reader as `phone_logs`. A process restart keeps the same uid. | Chrome DevTools Protocol on `webview_devtools_remote_<pid>` (and `chrome_devtools_remote` when that is this app). The app must be inspectable: a debug build, or `WebView.setWebContentsDebuggingEnabled(true)`. When there is no socket, the frontend file stays empty and a short inspector note is shown; Pinky does not invent lines. Process-log `CONSOLE(...)` / Cordova lines are still stored in the frontend file when they appear. | Files for 3 days. Isolated WebView processes are included when they share the app's uid. |
| iPhone, CoreDevice or Pinky on the iPhone (including from a Mac, and from Windows through that Mac's Remote agents) | Process-filtered os_trace streams of the app's bundle, not the whole-device `syslog_relay`. The person's follow is held separately from a task's, so ending a task does not drop the stream. | Safari Web Inspector (`com.apple.webinspector`), the same path as Safari's Develop menu. Settings > Safari > Advanced > Web Inspector must be on; on iOS 16.4 or later a production WKWebView must set `isInspectable`. When that is not possible, the frontend file stays empty; the pane shows a short inspector note, and the limits are in the operation manual. | The phone itself keeps no older process log a computer can read; files on the computer start when capture starts. The app in front is known when Pinky has recently observed the screen; otherwise the person picks from the list. |
| iOS Simulator | Nothing | Nothing | A Simulator's logs stay on the Mac; this pane does not collect them. |
| Pinky running on the Android phone itself (`internal/driver/android/local`) | Nothing | Nothing | That driver has no logcat. The tab stays disabled. |

The same limit holds on a Mac, Windows and Linux: Android needs adb, an iPhone needs the lockdown connection the driver already has (cable or Wi-Fi). Pinky does not add a Windows-only or Mac-only log path.

This follows how Android Studio Logcat, Xcode / Console, Chrome DevTools and Safari Web Inspector behave: collection is independent of a test run, native and JS consoles are separate sources, and old files are rotated or removed. The person reads the files in the system's viewer rather than a live list in the pane.

## Tests

`internal/applogstore` (write, read, 3-day prune, a separate folder and file per app), `internal/driver/cdpconsole` (Chrome / WebKit console events), `internal/driver/android/webview_test.go` (socket discovery), `internal/driver/ios/webview_test.go` (Web Inspector disabled), `internal/gateway/applogcapture_test.go` (collection without a task, files, frontend attach or reason, prune, StopAppLogs does not drop the person's follow), `internal/mcp/logs_test.go` and `internal/remotepinky/logs_test.go` (token, capture, app and source, file download), `ui/devicelogs_test.go` (no live list, Open file and Open folder, Native default, a separate file per app, Frontend/Native switch the target file, hide tab does not stop capture or delete files, Copy/Save/Clear/Filter/Pause gone).
