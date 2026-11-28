package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	mg "github.com/egoist/mygo/ui"

	"github.com/DIYgod/pinky/internal/gateway"
	"github.com/DIYgod/pinky/internal/secret"
	"github.com/DIYgod/pinky/ui/fakeapi"
)

func TestRuntimeLogsFilterAndSave(t *testing.T) {
	ta := newTestApp(t, fakeapi.OnePhone)
	ta.sync()
	ta.sel = "pixel-9"
	tt := mg.NewTester(ta.view, 1280, 820)
	if err := tt.Click("More phone controls"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Runtime logs"); err != nil {
		t.Fatalf("no runtime logs: %v: %q", err, tt.Texts())
	}
	ta.waitFor(t, "the log lines", func() bool { return len(ta.logs.lines) == 2 && !ta.logs.loading })
	tt.Frame()
	if hasText(tt, "s3cret-value") {
		t.Fatalf("the password is on screen: %q", tt.Texts())
	}
	mustHave(t, tt, "Runtime logs · Pixel 9", "phone is ready", "[redacted]")
	if err := tt.Click("Errors"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if hasText(tt, "phone is ready") {
		t.Fatalf("info line stayed: %q", tt.Texts())
	}
	if !hasText(tt, "[redacted]") {
		t.Fatalf("error line gone: %q", tt.Texts())
	}
	if err := tt.Click("Save"); err != nil {
		t.Fatal(err)
	}
	ta.waitFor(t, "the saved file", func() bool {
		for _, m := range ta.toasts {
			if strings.Contains(m, "Saved ") {
				return true
			}
		}
		return false
	})
	dir, err := ta.exportTo()
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("export dir: %v %v", entries, err)
	}
	data, err := os.ReadFile(filepath.Join(dir, entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "s3cret-value") || !strings.Contains(string(data), "[redacted]") {
		t.Fatalf("saved file %q", data)
	}
	if strings.Contains(string(data), "phone is ready") {
		t.Fatal("the save included a line the filter hid")
	}
}

func TestAutoUnlockStaysOffUntilAsked(t *testing.T) {
	ta := newTestApp(t, fakeapi.Locked)
	store := ta.opt.Secrets.(*secret.Memory)
	if err := store.Save(secret.PINAccount("pixel-9"), "2468"); err != nil {
		t.Fatal(err)
	}
	ta.waitFor(t, "the keychain", func() bool { return ta.pin.ready && ta.pin.saved["pixel-9"] })
	if ta.settings.AutoUnlock || ta.settings.AutoEnterPassword {
		t.Fatal("automatic unlock is on by default")
	}
	if ta.devices[0].Status != gateway.DeviceLocked && len(ta.needs) == 0 {
		t.Fatal("the phone unlocked with the switches off")
	}
	if ta.api.ReachCount("pixel-9") != 0 {
		t.Fatalf("ReachLock ran %d times", ta.api.ReachCount("pixel-9"))
	}
}

func TestAutoUnlockEntersTheSavedPINOnce(t *testing.T) {
	ta := newTestApp(t, fakeapi.Locked)
	store := ta.opt.Secrets.(*secret.Memory)
	if err := store.Save(secret.PINAccount("pixel-9"), "2468"); err != nil {
		t.Fatal(err)
	}
	ta.waitFor(t, "the keychain", func() bool { return ta.pin.ready && ta.pin.saved["pixel-9"] })
	ta.settings.UnlockFromComputer = true
	ta.settings.AutoUnlock = true
	ta.settings.AutoEnterPassword = true
	ta.considerAutoUnlock()
	ta.waitFor(t, "the phone to unlock", func() bool {
		d := ta.device("pixel-9")
		return d != nil && d.Status != gateway.DeviceLocked
	})
	tt := mg.NewTester(ta.view, 1280, 820)
	if hasText(tt, "2468") {
		t.Fatalf("the PIN is on screen: %q", tt.Texts())
	}
	if pin, err := store.Reveal(t.Context(), secret.PINAccount("pixel-9"), "test"); err != nil || pin != "2468" {
		t.Fatalf("keychain %q %v", pin, err)
	}
	if ta.api.ReachCount("pixel-9") != 0 {
		t.Fatalf("typed the passcode by bringing up the pad instead: %d", ta.api.ReachCount("pixel-9"))
	}
}

func TestAutoUnlockWithoutThePasscodeDoesNotType(t *testing.T) {
	ta := newTestApp(t, fakeapi.Locked)
	store := ta.opt.Secrets.(*secret.Memory)
	if err := store.Save(secret.PINAccount("pixel-9"), "2468"); err != nil {
		t.Fatal(err)
	}
	ta.waitFor(t, "the keychain", func() bool { return ta.pin.ready && ta.pin.saved["pixel-9"] })
	ta.settings.UnlockFromComputer = true
	ta.settings.AutoUnlock = true
	ta.considerAutoUnlock()
	ta.waitFor(t, "one reach", func() bool { return ta.api.ReachCount("pixel-9") == 1 })
	if ta.devices[0].Status != gateway.DeviceLocked && len(ta.needs) == 0 {
		t.Fatal("the phone unlocked without permission to type the passcode")
	}
	ta.sync()
	if ta.api.ReachCount("pixel-9") != 1 {
		t.Fatalf("tried again: %d", ta.api.ReachCount("pixel-9"))
	}
}

func TestPhoneAutoUnlockOverridesSafety(t *testing.T) {
	s := DefaultSettings()
	if s.AutoUnlock || s.AutoEnterPassword || s.autoUnlockOn("pixel") {
		t.Fatal("defaults are on")
	}
	s.UnlockFromComputer = true
	s.AutoUnlock = true
	s.AutoEnterPassword = true
	if !s.autoUnlockOn("pixel") || !s.phoneAutoEnter("pixel") {
		t.Fatal("a phone did not follow Safety")
	}
	s.setPhoneAutoUnlock("pixel", false)
	if s.autoUnlockOn("pixel") || !s.AutoUnlock {
		t.Fatal("the phone's switch did not override Safety")
	}
	cloned := s.clone()
	cloned.setPhoneAutoEnter("pixel", false)
	if !s.phoneAutoEnter("pixel") {
		t.Fatal("changing the copy changed the original")
	}
	s.clearPhoneAutoUnlock("pixel")
	if !s.autoUnlockOn("pixel") {
		t.Fatal("clearing the phone's choice did not follow Safety")
	}
}
