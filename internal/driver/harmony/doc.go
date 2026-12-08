// Package harmony drives HarmonyOS NEXT / OpenHarmony phones through hdc
// and the device-side uitest tooling, the way the Android driver uses adb
// and scrcpy and the iOS driver uses CoreDevice or WebDriverAgent.
//
// What works end to end when hdc is on PATH and the phone has USB debugging
// (or a TCP connect key) trusted: discovery, screenshot, uitest layout
// observe, tap/swipe/drag/key/type, app list and launch, wake, and a
// best-effort PIN unlock. Live H.264 mirroring is not available through
// hdc the way scrcpy or CoreDevice streams are; Stream returns
// ErrUnsupported and the gateway falls back to screenshots where it can.
// Biometric unlock and pattern locks are unsupported.
package harmony
