package harmony

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/DIYgod/pinky/internal/driver"
)

func TestParseScreenOn(t *testing.T) {
	if !parseScreenOn("Current screen state: ON / AWAKE") {
		t.Fatal("expected on")
	}
	if parseScreenOn("screen_off asleep") {
		t.Fatal("expected off")
	}
}

func TestWakeUnlock(t *testing.T) {
	locked := true
	run := func(ctx context.Context, args ...string) ([]byte, []byte, error) {
		key := strings.Join(args, " ")
		switch {
		case strings.Contains(key, "PowerManagerService") || (strings.Contains(key, "hidumper") && strings.Contains(key, "3301")):
			return []byte("screen state: off"), nil, nil
		case strings.Contains(key, "power-shell wakeup"):
			return []byte("WakeupDevice is called"), nil, nil
		case strings.Contains(key, "WindowManagerService"):
			if locked {
				return []byte("Keyguard isShowing=true"), nil, nil
			}
			return []byte("Keyguard isShowing=false"), nil, nil
		case strings.Contains(key, "dumpLayout"):
			return []byte("ok"), nil, nil
		case strings.Contains(key, "file recv") && strings.Contains(key, "layout"):
			body := `{"root":{"attributes":{"bounds":"[0,0][100,200]"},"children":[{"attributes":{"type":"Text","text":"输入密码"}}]}}`
			if !locked {
				body = `{"root":{"attributes":{"bounds":"[0,0][100,200]"},"children":[]}}`
			}
			return nil, nil, writeFile(args[len(args)-1], body)
		case strings.Contains(key, "uiInput swipe"), strings.Contains(key, "uiInput text"), strings.Contains(key, "keyEvent"):
			if strings.Contains(key, "uiInput text") {
				locked = false
			}
			return []byte("ok"), nil, nil
		case strings.Contains(key, "DisplayManagerService"):
			return []byte("resolution 1080x2400"), nil, nil
		default:
			return []byte(""), nil, nil
		}
	}
	d := newDevice(Config{Client: &Client{Run: run}}, testInfo())
	if err := d.Wake(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := d.Unlock(context.Background(), "1234"); err != nil {
		t.Fatal(err)
	}
	if locked {
		t.Fatal("still locked")
	}
	if err := d.Unlock(context.Background(), ""); !errors.Is(err, driver.ErrPINNotEntered) {
		t.Fatalf("err %v", err)
	}
}
