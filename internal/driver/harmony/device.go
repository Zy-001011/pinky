package harmony

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/screen"
)

// Device is one HarmonyOS phone driven through hdc + uitest.
type Device struct {
	cfg  Config
	info driver.Info
	c    *Client

	mu        sync.Mutex
	closed    bool
	inputNote string
	sizeW     int
	sizeH     int
	cast      *liveCasting // active H.264 mirror session, if any
	// lastCastExt is the extension basename that last produced H.264 on
	// this phone; startCasting tries it first. Empty until one succeeds.
	lastCastExt string

	// Mirror touch is coalesced: hdc uitest has no raw down/move/up stream.
	// Down/move only record points; up emits one click, longClick, or swipe.
	touchMu     sync.Mutex
	touchDown   bool
	touchStart  time.Time
	touchStartP screen.Point
	touchLastP  screen.Point
}

func newDevice(cfg Config, info driver.Info) *Device {
	cfg.defaults()
	return &Device{cfg: cfg, info: info, c: cfg.Client}
}

// Info implements driver.Device.
func (d *Device) Info() driver.Info { return d.info }

// Close implements driver.Device.
func (d *Device) Close() error {
	d.mu.Lock()
	d.closed = true
	c := d.cast
	d.cast = nil
	d.mu.Unlock()
	if c != nil {
		_ = c.Close()
	}
	return nil
}

func (d *Device) acting(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return fmt.Errorf("harmony %s: %w", d.info.ID, driver.ErrOffline)
	}
	return nil
}

func (d *Device) setInputNote(note string) {
	d.mu.Lock()
	d.inputNote = note
	d.mu.Unlock()
}

// TakeInputNote implements driver.InputNoter.
func (d *Device) TakeInputNote() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := d.inputNote
	d.inputNote = ""
	return n
}

func (d *Device) rememberSize(w, h int) {
	if w <= 0 || h <= 0 {
		return
	}
	d.mu.Lock()
	d.sizeW, d.sizeH = w, h
	d.mu.Unlock()
}

func (d *Device) knownSize() (w, h int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.sizeW, d.sizeH
}

// screenSize returns the phone's pixel size, preferring a remembered
// screenshot/layout size, else a hidumper probe.
func (d *Device) screenSize(ctx context.Context) (int, int, error) {
	if w, h := d.knownSize(); w > 0 && h > 0 {
		return w, h, nil
	}
	w, h, err := probeDisplaySize(ctx, d.c, d.info.ID)
	if err != nil {
		return 0, 0, err
	}
	d.rememberSize(w, h)
	return w, h, nil
}

var (
	_ driver.Device       = (*Device)(nil)
	_ driver.InputNoter   = (*Device)(nil)
	_ driver.Toucher      = (*Device)(nil)
	_ driver.Dragger      = (*Device)(nil)
	_ driver.Waker        = (*Device)(nil)
	_ driver.Unlocker     = (*Device)(nil)
	_ driver.LockReporter = (*Device)(nil)
)
