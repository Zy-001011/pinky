# Vendored go-ios (Pinky)

Module path remains `github.com/danielpaulus/go-ios`.

Base: DIYgod `pin-device-certificate` (`53a1fc8`) — TLS pair-record pin
(see danielpaulus/go-ios#892).

Pinky additions in `ios/webinspector`:
- exclusive page inspector WebSocket (`sessionMu`)
- `_rpc_forwardDidClose:` via `CloseInspectorSocket` when the DevTools client detaches
- wait for both CDP forwarder goroutines so `NextEvent` is not left zombie

Pinky's `go.mod` has `replace github.com/danielpaulus/go-ios => ./third_party/go-ios`.
Drop the vendor once upstream has both the TLS pin and the CDP session release.
