package harmony

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/screen"
)

// ScreenOn implements driver.Waker via hidumper power / display state.
func (d *Device) ScreenOn(ctx context.Context) (bool, error) {
	if err := d.acting(ctx); err != nil {
		return false, err
	}
	out, err := d.c.ShellText(ctx, d.info.ID, "hidumper", "-s", "PowerManagerService", "-a")
	if err != nil {
		out, err = d.c.ShellText(ctx, d.info.ID, "hidumper", "-s", "3301", "-a")
	}
	if err != nil {
		return false, fmt.Errorf("harmony screen on: %w", err)
	}
	return parseScreenOn(out), nil
}

func parseScreenOn(s string) bool {
	l := strings.ToLower(s)
	switch {
	case strings.Contains(l, "awake"), strings.Contains(l, "screen_on"), strings.Contains(l, "state=on"),
		strings.Contains(l, "screen state: on"), strings.Contains(l, "screenstate: on"):
		return true
	case strings.Contains(l, "asleep"), strings.Contains(l, "screen_off"), strings.Contains(l, "state=off"),
		strings.Contains(l, "screen state: off"), strings.Contains(l, "screenstate: off"):
		return false
	}
	// Default: if wakeup was never needed, treat as on when ambiguous.
	return !strings.Contains(l, "off")
}

// Wake implements driver.Waker via power-shell wakeup.
func (d *Device) Wake(ctx context.Context) error {
	if err := d.acting(ctx); err != nil {
		return err
	}
	if on, err := d.ScreenOn(ctx); err == nil && on {
		return nil
	}
	_, err := d.c.Shell(ctx, d.info.ID, "power-shell", "wakeup")
	if err != nil {
		return fmt.Errorf("harmony wake: %w", err)
	}
	return nil
}

// Locked implements driver.LockReporter. Best-effort from layout + hidumper.
func (d *Device) Locked(ctx context.Context) (bool, error) {
	if err := d.acting(ctx); err != nil {
		return false, err
	}
	out, err := d.c.ShellText(ctx, d.info.ID, "hidumper", "-s", "WindowManagerService", "-a")
	if err == nil {
		l := strings.ToLower(out)
		if strings.Contains(l, "keyguard") && (strings.Contains(l, "showing=true") ||
			strings.Contains(l, "isShowing=true") || strings.Contains(l, "iskeyguardshowing=true")) {
			return true, nil
		}
		if strings.Contains(l, "keyguard") && (strings.Contains(l, "showing=false") ||
			strings.Contains(l, "isShowing=false")) {
			return false, nil
		}
	}
	// Fallback: look at a quick layout dump for lock-screen cues.
	raw, err := d.dumpLayout(ctx)
	if err != nil {
		return false, nil // unknown; do not block agents
	}
	s := strings.ToLower(string(raw))
	if strings.Contains(s, "keyguard") || strings.Contains(s, "lockscreen") ||
		strings.Contains(s, "锁屏") || strings.Contains(s, "输入密码") ||
		strings.Contains(s, "enter password") || strings.Contains(s, "swipe to unlock") {
		return true, nil
	}
	return false, nil
}

// Unlock implements driver.Unlocker with a best-effort PIN path:
// wake → swipe up → type PIN → Enter. Pattern / biometric unlock is
// unsupported. Returns ErrPINNotEntered when the pad never appeared,
// ErrLocked when still locked after one attempt.
func (d *Device) Unlock(ctx context.Context, pin string) error {
	if err := d.acting(ctx); err != nil {
		return err
	}
	pin = strings.TrimSpace(pin)
	if pin == "" {
		return fmt.Errorf("harmony unlock: empty PIN: %w", driver.ErrPINNotEntered)
	}
	if err := d.Wake(ctx); err != nil {
		return err
	}
	w, h, err := d.screenSize(ctx)
	if err != nil || w <= 0 || h <= 0 {
		return fmt.Errorf("harmony unlock: screen size unknown, unlock on the phone: %w", driver.ErrPINNotEntered)
	}
	// Swipe up from lower third to reveal the PIN pad.
	from := screen.Point{X: w / 2, Y: h * 4 / 5}
	to := screen.Point{X: w / 2, Y: h / 5}
	if err := d.Swipe(ctx, from, to, 400*time.Millisecond); err != nil {
		return fmt.Errorf("harmony unlock: %w", err)
	}
	if err := sleepCtx(ctx, 400*time.Millisecond); err != nil {
		return err
	}
	locked, _ := d.Locked(ctx)
	if !locked {
		// Already unlocked after the swipe (no PIN).
		return nil
	}
	// Type PIN into the focused field / keyEvent digits.
	if _, err := d.c.Shell(ctx, d.info.ID, "uitest", "uiInput", "text", pin); err != nil {
		for _, r := range pin {
			if r < '0' || r > '9' {
				return fmt.Errorf("harmony unlock: non-digit PIN and text inject failed: %w", driver.ErrPINNotEntered)
			}
			_, err := d.c.Shell(ctx, d.info.ID, "uitest", "uiInput", "keyEvent", string(r))
			if err != nil {
				return fmt.Errorf("harmony unlock: could not enter PIN: %w", driver.ErrPINNotEntered)
			}
		}
	}
	_ = d.Key(ctx, driver.KeyEnter)
	if err := sleepCtx(ctx, 800*time.Millisecond); err != nil {
		return err
	}
	still, err := d.Locked(ctx)
	if err != nil {
		return err
	}
	if still {
		return fmt.Errorf("harmony unlock: still locked after PIN: %w", driver.ErrLocked)
	}
	return nil
}
