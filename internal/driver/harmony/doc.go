// Package harmony drives HarmonyOS NEXT / OpenHarmony phones through hdc
// and the device-side uitest tooling, the way the Android driver uses adb
// and scrcpy and the iOS driver uses CoreDevice or WebDriverAgent.
//
// What works end to end when hdc is on PATH and the phone has USB debugging
// (or a TCP connect key) trusted: discovery, screenshot, uitest layout
// observe, tap/swipe/drag/key/type, app list and launch, wake, a
// best-effort PIN unlock, and live H.264 mirroring when a Huawei-signed
// casting extension is available on the host (HOScrcpy protocol over
// hdc fport + gRPC). Pinky does not ship that proprietary .so; see
// findCastingExtension and docs/notes/harmony.md. Biometric unlock and
// pattern locks are unsupported.
package harmony
