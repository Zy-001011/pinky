# HarmonyOS driver (hdc)

Pinky drives **HarmonyOS NEXT / OpenHarmony** phones through the host `hdc` CLI and on-device `uitest` / `aa` / `bm` / `power-shell` tools. HarmonyOS 2–4 phones that still run Android keep using the Android (adb/scrcpy) driver; they are not this package.

## Transport

- Discovery: `hdc list targets` / `list targets -v`
- Shell: `hdc -t <connectKey> shell …`
- Files: `hdc -t <connectKey> file recv|send`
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
| Live H.264 Stream / mirror | **No** — `Stream` returns `ErrUnsupported` |
| Companion / scrcpy / CoreDevice | N/A |

## Host setup

1. Install **hdc** (DevEco Studio / HarmonyOS SDK) and put it on `PATH`.
2. On the phone: enable Developer options and USB debugging (HarmonyOS NEXT). Trust this computer when prompted.
3. Check: `hdc list targets` shows the connect key as Connected.
4. Optional TCP: `hdc tconn <ip>:<port>` then the connect key looks like `127.0.0.1:5555` (listed as wifi).

Without hdc, the provider lists no phones and `CheckHost` reports `Missing: hdc`.

On Windows, every `hdc` invocation uses `CREATE_NO_WINDOW` / `HideWindow` so the gateway's discovery loop (about every 2s) does not flash a console window.

## Gaps vs Android / iOS

- No continuous HID touch stream: mirror finger tracking is approximated (click / short swipe).
- No encoded video mirror: the UI falls back to screenshots where the gateway allows.
- Unlock is not an official hdc API; wrong PIN still consumes one attempt — Pinky never retries.
- App names in `Apps` are often the bundle id until a richer dump is available.
