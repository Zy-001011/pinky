# Fork sync (2026-11-28)

This branch of [Zy-001011/pinky](https://github.com/Zy-001011/pinky) starts at the official release **v2026.1128.2** (`8f5240654b8b79718cef55671acd3ec7bd0304b1`, `chore(release): 2026.1128.2` on [DIYgod/pinky](https://github.com/DIYgod/pinky)). Nothing was pushed to that repository, and no `v*` tag was created here.

`pinky-test-new` had merged official v2026.1111.6 and added a WebDriverAgent helper setup on the Add phone screen. Official later shipped its own Pinky-on-iPhone install. That fork commit is not in this branch: bringing it back would replace the official flow.

Official already has **Unlock without asking** (a time-bounded window for agent steps). This branch adds device runtime logs and the separate, default-off **Unlock automatically** / **Enter the saved passcode automatically** switches, and does not replace that official window.

## Version

Source stays `0.0.0-dev`, as a build from source does upstream (`docs/RELEASING.md`). A development build does not check for updates, so it does not nag against the official release.

A built artifact from this branch should be stamped **2026.1128.90** before it is built, which compares newer than v2026.1128.2:

```sh
go run ./scripts/release stamp 2026.1128.90
```

That writes the version into the checkout's `cmd/pinky/mygo.json` for that build only. It is not committed, and it is not a GitHub Release.

## Older iPhones from Windows

Official already has **Settings › Agents › Remote agents** (off by default, `127.0.0.1:7465`, agent token, optional `tailscale serve --bg 7465`). This branch does not invent a second gateway, and it does not try to install the iPhone helper or attach an iPhone over USB from Windows.

On the Mac that holds the phone (the helper is still installed there, with Xcode or `pinkyctl helper install`):

1. Turn on **Settings › Agents › Remote agents**.
2. To let another computer on the LAN reach it, also turn on **Allow other computers to connect** (still token-protected; a warning is shown). Prefer **Tailscale** when you can: run the `tailscale serve --bg 7465` command the page shows, and copy the HTTPS tailnet URL. Pinky then stays on this computer only.
3. Copy the URL and the agent token (`pinky token`, or Show / Copy in that page).

On Windows Pinky (or any other computer):

1. Open **Settings › Agents › Pinky on another computer**, turn on **Use phones on another computer**, paste the URL and token, and click **Connect**. The token is kept in this computer's keychain.
2. Phones plugged into the Mac appear in the sidebar. Ask Pinky on this computer talks to the Mac over the official MCP Streamable HTTP path. Approvals still appear in Pinky on the Mac (or in the browser, if **Answer approvals in the browser** is on there). The cable stays on the Mac.

The running app leaves Options.Secrets unset, which means the system keychain (Windows Credential Manager on Windows). Connect now saves the token there, as Unlock and Ask Pinky's API keys already do, and only shows the keychain error when that store cannot keep secrets.

The older-iPhone path follows an iPhone already in the list (not only one that appeared after Add phone opened), so a helper already on that phone is the install target. After install, the regular steps focus that phone. A listed iPhone that does not answer is shown on the plug-in step instead of leaving “Looking for your iPhone…”. If the computer still does not list the phone at all (no USB trust, cable, or Apple Mobile Device Service), that is the same official limit as before.

Remaining limits: an expired 7-day free-Apple-ID helper signature still needs re-signing on a Mac; a generic app named only “Pinky” is not treated as the helper; exposing the endpoint on the LAN means anyone with the token can ask to use the phones.


## 2026-11-28 (T-3, T-4, T-5)

- **T-3 remote screen.** The official web-mirror viewer is mounted on the Remote agents HTTP server at `GET /mirror/ws`, after the agent token check and before MCP's GET-without-session 405. The 127.0.0.1:7466 listener stays off unless the person turns Web mirror on, and is still loopback-only. A Windows (or any) Pinky that already lists phones via `GET /phones` opens that WebSocket with the same keychain token, asks for Annex B `format=packets`, and shows the live picture in the usual Phone bezel. Taps and Home/Back go on the same socket when the agent token is accepted. Approvals, helper install, USB, and Checkup stay on the computer that holds the cable. The agent token is required; the path is off unless Remote agents is on and this fork attached the mirror.

- **T-4 memory / stutter.** No unbounded official cache was confirmed as the sole cause of "the computer gets slower the longer Pinky runs." A real follow that the fork added was left running: an iPhone's syslog_relay (capped at 2000 lines) stayed up after Runtime logs closed. Closing the dialog now stops the follow and drops the buffer. Other retained-but-bounded areas (media cache 400, task history 50, toast slice cleared each frame, video player newest frame only) were left as they are.

- **T-5 keep the phone after a task.** Official `switchBackLater` moved a phone back to Automatic/CoreDevice `switchBackAfter` (30 s) after a task that had used the helper, by `switchTo("")` → `setOffline` → `Device.Close`. `WDADevice.Close` stops the helper runner Pinky started. That looks like an intermittent disconnect after Ask Pinky / MCP ends, especially when CoreDevice does not come back (older iPhones, a slow reopen). A phone that is still open, or still coming up (passcode before the helper starts), now stays on the working connection. The person's Settings choice still wins if they change it. Expected remaining disconnects: unplugging the cable, a lost trust prompt, helper signature expiry (7-day free Apple ID), Pause/Remove in the UI, a failed USB/usbmux listing, or the phone itself going away on Wi-Fi.

## 2026-11-30 (T-6, T-7, T-8)

- **T-6 official updates.** Official `DIYgod/pinky` moved from `v2026.1128.2` (`8f524065`) to `v2026.1130.1` (`d1a8ddbe`, also `upstream/main`) with Unlock without asking 12/24 hour lengths, holding automatic updates while that window is on, Windows Claude Desktop `.mcpb` open, traffic body decode, and app notes on first screen. A dry-run merge conflicts only in `docs/notes/client.md`. Official was not merged into this branch; see the session report.

- **T-7 log pane and remote logs.** The Tasks pane has a Logs tab. Hiding the view (switching back to Tasks) does not stop the follow or drop the buffer (the 2000-line cap still applies). The follow stops when logs are turned off or the phone goes away. **Copy** copies the full filtered buffer. Windows reads Android logcat locally; a Mac reads an iPhone's syslog; Windows can read that iPhone log through the Mac's Remote agents endpoint at `GET /logs?device=`, with the same agent token as `/mcp`, `/phones` and `/mirror/ws`. `GET /phones` now reports whether a phone has logs.
- **T-8 no unlock on screen-off.** Pinky no longer calls Unlock or ReachLock, and no longer opens the system's credential prompt, just because the phone locked or its screen went off, even if a PIN is saved and the automatic switches are on. Official Unlock without asking for agent steps is unchanged.

## 2026-11-30 (app logs in the Tasks pane)

- The Logs tab no longer shows the phone's whole system log. **Select app** shows only that app's lines (Android `logcat` by uid, iPhone process-filtered os_trace, not syslog_relay). It defaults to the app in front when known, with **Follow current**. **Native** (原生, default) is the app's process log; **Frontend** (前端) is that app's WebView / JS console lines already present in the same process log (Chromium CONSOLE / CordovaLog on Android; JavaScriptCore / WebKit Console on an iPhone when they appear). Hide-without-unload, the 2000-line cap, Filter, and Copy are unchanged. Remote agents accept `GET /logs?device=&app=&source=` and `GET /apps?device=`. Official was not merged.

## 2026-11-30 (file-backed app logs, real frontend consoles)

- The Logs tab writes each app's native and frontend lines to files under Pinky's data directory (`app-logs/`), keeps them for 3 days, and tails the files. Collection no longer depends on a running task; ending `phone_logs` does not stop the person's follow. Copy, Save, Clear and Pause are gone; Open folder remains. Frontend attaches Android WebView CDP (`webview_devtools_remote_*`) and iOS Safari Web Inspector when the device allows it, with a clear empty state when it does not. Remote agents add `POST`/`DELETE /logs/capture`. Official was not merged.

## 2026-11-30 (open the log files, no live list)

- The Logs tab no longer tails or lists lines. Collection is unchanged: each app has its own folder under `app-logs/<device>/<app>/`, with daily `native-YYYY-MM-DD.log` and `frontend-YYYY-MM-DD.log`, kept 3 days, independent of a running task. The pane keeps Select app, Follow current, Native (default) and Frontend, plus **Open file** and **Open folder**. Open file opens today's file in the default viewer; if that file is missing it reveals the app's folder instead. On a remote client, Open file fetches `GET /logs/file` and opens a local copy; Open folder explains that the originals stay on the computer that holds the phone. Hiding the tab does not stop capture or delete files. Official `v2026.1130.1` was not merged. The Chinese operation manual is `docs/操作手册.md`.

## 2026-11-30 (logs only during an agent task, safe folder names)

- Collection is no longer independent of a task. It starts when an AI-agent lease begins (the phone leaves 空闲 / Idle) and stays on for the whole task, then stops when the phone is idle again. Opening the Logs tab, selecting an app, or Open file / Open folder does not start capture. Folder names under `app-logs/` are sanitized (`com.foo.bar.app` → `com_foo_bar_app`) so macOS will not treat a folder as a bundle, with an `app.json` sidecar for the real package id. Official `v2026.1130.1` was not merged. The Chinese operation manual is `docs/操作手册.md`.

