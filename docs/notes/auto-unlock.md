# Unlock automatically

Two switches, both off until the person turns them on. They sit in Settings › Safety under **Unlock from this computer**, and again on each phone in Settings › Phones. A choice on a phone is kept for that phone; **Use the Safety setting** clears it so the phone follows Safety again. **Remove** beside a saved PIN deletes the passcode from the keychain, as it did before. Nothing here is written into `settings.json` except the switches. The passcode stays in the system keychain (`secret.PINAccount`).

Official Pinky already has **Unlock without asking** (GitHub #231): a per-phone, time-bounded window (1, 4 or 8 hours) that, after one confirmation, enters the saved PIN when an agent's step finds the phone locked. These automatic switches are separate. They try once per lock even when no agent is waiting, and they still confirm with the keychain before typing a passcode. A phone that already has an Unlock without asking window open is left to that path so the two do not race.

| Switch | Off (the default) | On |
| --- | --- | --- |
| Unlock automatically | Pinky waits for the unlock button, or for the person to unlock the phone. | When a phone Pinky can already unlock is locked, Pinky tries once per lock, without waiting for a click or for a handoff that only asks for the lock. |
| Enter the saved passcode automatically | That try only wakes the phone and brings up the passcode screen (`driver.ReachLocker`, the same wake and swipe as Unlock). It does not type. | The try is the existing Unlock: the keychain asks (Touch ID, Windows Hello, or the system's prompt) and then Unlock types the saved passcode. Clicking the unlock button still types it, whether or not this switch is on. |

Both do nothing while **Unlock from this computer** is off, on a phone whose driver cannot unlock, or where this computer has no keychain Pinky can use. A wrong passcode is not tried again until the person clicks Try again, as before. Agents never read the passcode: the automatic path uses the same `Gateway.Unlock` and `Options.PIN` as the button, and ReachLock does not ask for the passcode at all.

The passcode prompt iOS shows on the phone before Pinky on the iPhone may start is unchanged. Pinky does not type into that prompt; the person still enters it on the phone.

Where Unlock from this computer already works, this does too: a Mac (Touch ID or the Mac's password), Windows (Windows Hello) and Linux (the Secret Service). An iPhone's unlock uses the driver's existing path, on a Mac or on Windows and Linux where that driver already unlocks. A pattern lock is still unsupported.

## Tests

`internal/gateway/runtimelog_test.go` (`TestReachLockDoesNotReadThePIN`: the pad comes up, the PIN hook is not called, history has no PIN), `ui/devicelogs_test.go` (the switches start off, a phone unlocks once when both are on, and unlock-without-typing does not clear the lock or try twice).
