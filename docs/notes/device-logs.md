# App logs in the Tasks pane

The person can read one connected phone app's log from Pinky. This is not the phone's whole system log. Agents still use `phone_logs` for one app's own lines, with the same permission as before (`docs/notes/app-logs.md`).

## What the person gets

The right-hand pane that holds **Tasks** has a **Logs** tab next to it (and ⋯ under the mirror still opens that tab). The log fills the same region as the task list.

**Select app** chooses which app's *existing* files the person is viewing. The selector defaults to the app in front when Pinky can name it, and **Follow current** keeps the *view* on the front app until the person picks another. **Native** (the default, 原生) and **Frontend** (前端) choose which file Open file targets. **Open file** / **Open folder** open today's file or the app folder. The pane does not start, stop, or retarget writing. It does not tail, filter, or list log lines. There is no Filter, Copy, Save, Clear, or Pause button.

Collection runs only while an AI-agent task is running on that phone — the window when the sidebar leaves 空闲 / Idle. When the lease begins, Pinky starts an automatic writer that identifies the front app itself (Android: focused package; iPhone: accessibility / a screen Observe when needed) and writes native/frontend files. It keeps following the front app for the whole task and stops when the phone returns to Idle. Opening the Logs tab, selecting an app, Follow current, Open file, or Open folder does not start or retarget collection. Ending a task's `phone_logs` call does not tear down capture early; the lease end does. SpringBoard / an unnameable front app yields no file until an app can be named.

Lines are written to files as they arrive during a task, including errors, and kept for 3 days, then deleted. Closing the tab or switching to Tasks during a task does not stop collection or delete the files. If today's file is not there yet, **Open file** still opens the app's folder instead of failing silently, and does not start capture.

Values that look like a password, token or key (`password=`, `token:`, `Bearer …`) are replaced with `[redacted]` before a line is written. That is a filter, not a promise that a line holds no secret.

## Files and retention

Files live under Pinky's data directory, in `app-logs/<device>/<app>/`:

- macOS: `~/Library/Application Support/Pinky/app-logs/`
- Windows: `%LOCALAPPDATA%\Pinky\app-logs\`
- Linux: `~/.local/share/pinky/app-logs/` (or `$XDG_DATA_HOME/pinky/app-logs/`)

Folder names under `app-logs/` are sanitized: dots become underscores, and a trailing `.app`, `.bundle`, `.framework`, `.plugin` or `.appex` is rewritten so Finder will not treat the folder as a macOS bundle (for example `com.foo.bar.app` becomes `com_foo_bar_app`). A sidecar `app.json` in that folder holds the real package id and display name. Older 95/96 folders that used a raw package name are migrated to the new name when they can be renamed; a leftover `.app` path is never returned to Open folder.

Each source is a daily file, `native-YYYY-MM-DD.log` and `frontend-YYYY-MM-DD.log`. Files older than 3 days, or unused for 3 days, are deleted automatically. Nothing is written to the Desktop or to GrokBot work folders.

Capture still runs on the computer that holds the phone. Opening the Logs tab on a remote Windows client does not start capture on an idle Mac phone. The holding computer starts and stops capture with the lease and names the app itself. **Open file** on the remote client downloads today's file (`GET /logs/file?device=&app=&source=`) and opens a local copy; it does not start or retarget capture. **Open folder** on the remote client explains that the originals are on the other computer. The Logs UI does not POST/DELETE capture to drive writing; lease sync does.

## Where the lines come from

| Phone | Native (default) | Frontend | Limit |
| --- | --- | --- | --- |
| Android, from the computer (including Windows) | `logcat` for the app's uid (`--uid`, or a full dump filtered by uid on older Android), same reader as `phone_logs`. A process restart keeps the same uid. | Chrome DevTools Protocol on `webview_devtools_remote_<pid>` (and `chrome_devtools_remote` when that is this app). The app must be inspectable: a debug build, or `WebView.setWebContentsDebuggingEnabled(true)`. When there is no socket, the frontend file stays empty and a short inspector note is shown; Pinky does not invent lines. Process-log `CONSOLE(...)` / Cordova lines are still stored in the frontend file when they appear. | Files for 3 days. Isolated WebView processes are included when they share the app's uid. |
| iPhone, CoreDevice or Pinky on the iPhone (including from a Mac, and from Windows through that Mac's Remote agents) | Process-filtered os_trace streams of the app's bundle, not the whole-device `syslog_relay`. The person's view is separate from the lease writer. | Safari Web Inspector (`com.apple.webinspector`), the same path as Safari's Develop menu. Independently, while Pinky holds the phone it also serves a CDP 「网页调试口」 on all interfaces (default bind `0.0.0.0:9222`, `GET /json`; other machines use `http://<Mac-LAN-IP>:9222`) so external tools can attach the way Android uses `adb forward` to 9222 (Pinky is the CDP adapter — no remotedebug-ios-webkit-adapter; `/json` rewrites `webSocketDebuggerUrl` to the request Host **and the public proxy port** (not the loopback CDP port) so LAN clients can `Runtime.evaluate` through one port). Settings > Safari > Advanced > Web Inspector must be on; on iOS 16.4 or later a production WKWebView must set `isInspectable`. When that is not possible, the frontend file stays empty; the pane shows a short inspector note, and the limits are in the operation manual. | The phone itself keeps no older process log a computer can read; files on the computer start when the lease writer names an app. The writer uses the accessibility session and, when needed, Observes the screen to name the front app; SpringBoard is skipped. The Logs pane only picks which existing file to open. |
| iOS Simulator | Nothing | Nothing | A Simulator's logs stay on the Mac; this pane does not collect them. |
| Pinky running on the Android phone itself (`internal/driver/android/local`) | Nothing | Nothing | That driver has no logcat. The tab stays disabled. |

The same limit holds on a Mac, Windows and Linux: Android needs adb, an iPhone needs the lockdown connection the driver already has (cable or Wi-Fi). Pinky does not add a Windows-only or Mac-only log path.

Native and JS consoles stay separate sources, and old files are rotated or removed. Collection is tied to an agent-task lease and auto-identifies the app; the Logs pane is inspection only. The person reads the files in the system's viewer rather than a live list in the pane.

## Tests

`internal/applogstore` (write, read, 3-day prune, a separate folder and file per app, sanitized folder names including a package ending in `.app`, legacy folder migration, `app.json` sidecar), `internal/driver/cdpconsole` (Chrome / WebKit console events), `internal/driver/android/webview_test.go` (socket discovery), `internal/driver/ios/webview_test.go` (Web Inspector disabled), `internal/gateway/applogcapture_test.go` (capture starts with an agent-task lease, stays on for the whole task, stops on return to Idle, PersonAppLogs / ReadAppLogFile do not start capture while idle, frontend attach or reason, prune, StopAppLogs does not drop the person's follow mid-task), `internal/mcp/logs_test.go` and `internal/remotepinky/logs_test.go` (token, capture, app and source, file download), `ui/devicelogs_test.go` (opening the Logs tab alone does not start capture, capture starts with an agent task and stops when idle, no live list, Open file and Open folder, Native default, a separate sanitized folder per app, Frontend/Native switch the target file, hide tab does not stop capture during a task, Copy/Save/Clear/Filter/Pause gone).
