# HarmonyOS driver (hdc)

Pinky drives **HarmonyOS NEXT / OpenHarmony** phones through the host `hdc` CLI and on-device `uitest` / `aa` / `bm` / `power-shell` tools. HarmonyOS 2–4 phones that still run Android keep using the Android (adb/scrcpy) driver; they are not this package.

## Transport

- Discovery: `hdc list targets` / `list targets -v`
- Shell: `hdc -t <connectKey> shell …`
- Files: `hdc -t <connectKey> file recv|send`
- Port forward: `hdc -t <connectKey> fport` (live mirror)
- Backend name on `driver.Info`: `hdc`
- Platform id: `harmony`

## Capabilities

| Area | Status |
| --- | --- |
| List / Open / offline errors | Yes |
| Screenshot (`snapshot_display`, fallback `uitest screenCap`) | Yes |
| Observe (`uitest dumpLayout` → element tree) | Yes |
| Tap / long-press / swipe / drag / key | Yes (uitest uiInput) |
| Type + honest `text_verified` via InputNoter | Yes (layout read-back when possible) |
| Apps list (`bm dump -a`) / Launch (`aa start`) | Yes |
| Wake (`power-shell wakeup`) | Yes |
| Unlock (PIN best-effort: wake → swipe up → type PIN) | Best-effort; pattern/biometric unsupported |
| Live H.264 Stream / mirror | **Yes** — HOScrcpy-style uitest casting extension over gRPC (see below) |
| Companion / scrcpy / CoreDevice | N/A |

## Live mirror (H.264)

Pinky speaks the same host protocol as [HOScrcpy](https://gitcode.com/OpenHarmonyToolkitsPlaza/HOScrcpy): push a **Huawei-signed** casting `.so`, start it with `/system/bin/uitest start-daemon singleness --extension-name …`, wait for `localabstract:scrcpy_grpc_socket`, `hdc fport` to a local TCP port, then gRPC `ScrcpyService/onStart`. Annex-B H.264 arrives in `payload["data"].val_bytes`.

**Pinky does not ship that proprietary `.so` or the `hosScrcpy-*-beta.jar`.** At runtime it looks for:

1. `PINKY_HARMONY_CASTING_SO` — path to `libscreen_casting*.z.so` (or a `server_unix_*.z.so` from the SDK)
2. `PINKY_HOSCRCPY_JAR` — path to `hosScrcpy-*-beta.jar` (extracts the `.so` into the user cache)
3. `PINKY_HOSCRCPY_HOME` and common HOScrcpy / DevEco folders
4. An extension already on the phone under `/data/local/tmp/` (`pinky_casting.z.so`, `libscreen_casting.z.so`, …)

If none is found, `Stream` fails with a clear error (the UI keeps showing “no live picture”). The extension version must match the phone’s OS; a mismatch often shows up as a `Dlopen` / “symbol not found” / XPM line in hilog. Still screens do not push frames (HOScrcpy behaviour); Pinky caches the last config/IDR and `onRequestIDRFrame` for late viewers. A locked phone may stream black frames.

## Host setup

1. Install **hdc** (DevEco Studio / HarmonyOS SDK) and put it on `PATH`.
2. On the phone: enable Developer options and USB debugging (HarmonyOS NEXT). Trust this computer when prompted.
3. Check: `hdc list targets` shows the connect key as Connected.
4. Optional TCP: `hdc tconn <ip>:<port>` then the connect key looks like `127.0.0.1:5555` (listed as wifi).
5. For live mirror: install HOScrcpy once, or set `PINKY_HARMONY_CASTING_SO` / `PINKY_HOSCRCPY_JAR`.

Without hdc, the provider lists no phones and `CheckHost` reports `Missing: hdc`.

On Windows, every `hdc` invocation uses `CREATE_NO_WINDOW` / `HideWindow` so the gateway's discovery loop (about every 2s) does not flash a console window.

## Gaps vs Android / iOS

- No continuous HID touch stream: mirror finger tracking is approximated (click / short swipe).
- Live video depends on a Huawei-signed casting extension found on the host (not bundled).
- Unlock is not an official hdc API; wrong PIN still consumes one attempt — Pinky never retries.
- App names in `Apps` are often the bundle id until a richer dump is available.
