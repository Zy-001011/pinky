# Unlock automatically

Two switches, both off until the person turns them on, sit in Settings › Safety under **Unlock from this computer**, and again on each phone in Settings › Phones. A choice on a phone is kept for that phone; **Use the Safety setting** clears it so the phone follows Safety again. **Remove** beside a saved PIN deletes the passcode from the keychain, as it did before. Nothing here is written into `settings.json` except the switches. The passcode stays in the system keychain (`secret.PINAccount`).

Pinky does not unlock the phone, type a saved passcode, or open the system's credential prompt (Touch ID, Windows Hello, or the Windows password dialog) just because the screen turned off or the phone locked. That is true even if a PIN is saved and these switches are on. The screen stays off. The person unlocks the phone when they need it, with the Unlock button on the computer or on the phone.

Official **Unlock without asking** is separate: a per-phone, time-bounded window that, after one confirmation, enters the saved PIN when an agent's step finds the phone locked.

The passcode prompt iOS shows on the phone before Pinky on the iPhone may start is unchanged. Pinky does not type into that prompt; the person still enters it on the phone.

## Tests

`ui/devicelogs_test.go`: the switches start off; a lock and a screen-off do not call Unlock or ReachLock, and do not confirm the keychain, even when both switches are on and a PIN is saved. `internal/gateway/runtimelog_test.go` (`TestReachLockDoesNotReadThePIN`) is unchanged.
