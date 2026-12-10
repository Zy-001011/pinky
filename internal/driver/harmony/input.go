package harmony

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/screen"
)

const (
	noteUnread = "Pinky could not read the field back to check the text; look at the screen to be sure."
	noteHidden = "The field hides its text, so Pinky could not check what was typed."
)

// Tap implements driver.Device via uitest uiInput click/longClick.
func (d *Device) Tap(ctx context.Context, p screen.Point, opt driver.TapOptions) error {
	if err := d.acting(ctx); err != nil {
		return err
	}
	cmd := "click"
	if opt.LongPress {
		cmd = "longClick"
	}
	_, err := d.c.Shell(ctx, d.info.ID, "uitest", "uiInput", cmd, itoa(p.X), itoa(p.Y))
	if err != nil {
		return fmt.Errorf("harmony tap: %w", err)
	}
	return nil
}

// Swipe implements driver.Device via uitest uiInput swipe.
func (d *Device) Swipe(ctx context.Context, from, to screen.Point, dur time.Duration) error {
	if err := d.acting(ctx); err != nil {
		return err
	}
	speed := swipeSpeed(from, to, dur)
	_, err := d.c.Shell(ctx, d.info.ID, "uitest", "uiInput", "swipe",
		itoa(from.X), itoa(from.Y), itoa(to.X), itoa(to.Y), itoa(speed))
	if err != nil {
		return fmt.Errorf("harmony swipe: %w", err)
	}
	return nil
}

func swipeSpeed(from, to screen.Point, dur time.Duration) int {
	if dur <= 0 {
		return 600
	}
	dx, dy := to.X-from.X, to.Y-from.Y
	dist := dx*dx + dy*dy
	// approximate length without math.Sqrt dependency on float: use abs sum.
	approx := abs(dx) + abs(dy)
	if approx <= 0 {
		return 600
	}
	_ = dist
	pps := int(float64(approx) / dur.Seconds())
	if pps < 200 {
		pps = 200
	}
	if pps > 40000 {
		pps = 40000
	}
	return pps
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// Drag implements driver.Dragger via uitest uiInput drag (single segment).
// Multi-stop drags are walked as successive drag/swipe legs ending with a lift.
func (d *Device) Drag(ctx context.Context, g driver.Drag) error {
	if err := d.acting(ctx); err != nil {
		return err
	}
	from := g.From
	if g.Hold > 0 {
		if err := d.Tap(ctx, from, driver.TapOptions{LongPress: true}); err != nil {
			return err
		}
		if err := sleepCtx(ctx, g.Hold); err != nil {
			return err
		}
	}
	at := from
	for _, stop := range g.Stops {
		speed := swipeSpeed(at, stop.Point, stop.Move)
		_, err := d.c.Shell(ctx, d.info.ID, "uitest", "uiInput", "drag",
			itoa(at.X), itoa(at.Y), itoa(stop.Point.X), itoa(stop.Point.Y), itoa(speed))
		if err != nil {
			return fmt.Errorf("harmony drag: %w", err)
		}
		at = stop.Point
		if stop.Pause > 0 {
			if err := sleepCtx(ctx, stop.Pause); err != nil {
				return err
			}
		}
	}
	return nil
}

// touchClickDist is the max pixel travel treated as a tap (HOScrcpy).
const touchClickDist = 16

// touchLongPress is how long a nearly-stationary press becomes longClick.
const touchLongPress = 700 * time.Millisecond

// touchGesture is the single uitest action emitted on TouchUp.
type touchGesture struct {
	Kind     string // "click", "longClick", or "swipe"
	From, To screen.Point
	Speed    int // swipe velocity only
}

// decideTouchGesture chooses click / longClick / swipe from a down→up path.
// Pure: used by Touch and unit tests. No hdc I/O.
func decideTouchGesture(start, end screen.Point, elapsed time.Duration) touchGesture {
	dx, dy := end.X-start.X, end.Y-start.Y
	dist := int(math.Sqrt(float64(dx*dx + dy*dy)))
	if dist < touchClickDist {
		if elapsed >= touchLongPress {
			return touchGesture{Kind: "longClick", From: start, To: start}
		}
		return touchGesture{Kind: "click", From: start, To: start}
	}
	speed := 600
	if elapsed > 0 {
		speed = int(float64(dist) / elapsed.Seconds())
		if speed < 200 {
			speed = 200
		}
		if speed > 40000 {
			speed = 40000
		}
	}
	return touchGesture{Kind: "swipe", From: start, To: end, Speed: speed}
}

// Touch implements driver.Toucher. hdc uitest has no raw down/move/up
// stream like scrcpy: mirror sends down/move/up, but we only talk to the
// phone on up — one click, longClick, or swipe. Invoking hdc on down or
// move flooded the per-device call queue and broke swipes and dock keys.
// Points are in the live Stream's picture pixels (driver.Toucher); when a
// casting session is running at a scaled size they are mapped to screen
// pixels for uitest.
func (d *Device) Touch(ctx context.Context, a driver.TouchAction, p screen.Point) error {
	if err := d.acting(ctx); err != nil {
		return err
	}
	p = d.pictureToScreen(p)
	switch a {
	case driver.TouchDown:
		d.touchMu.Lock()
		d.touchDown = true
		d.touchStart = time.Now()
		d.touchStartP, d.touchLastP = p, p
		d.touchMu.Unlock()
		return nil
	case driver.TouchMove:
		d.touchMu.Lock()
		if d.touchDown {
			d.touchLastP = p
		}
		d.touchMu.Unlock()
		return nil
	case driver.TouchUp:
		d.touchMu.Lock()
		start := d.touchStartP
		last := d.touchLastP
		began := d.touchStart
		wasDown := d.touchDown
		d.touchDown = false
		d.touchMu.Unlock()
		if !wasDown {
			// Orphan up: treat as a tap at the up point.
			start, last, began = p, p, time.Now()
		} else {
			last = p // final up position wins over last move
		}
		g := decideTouchGesture(start, last, time.Since(began))
		var err error
		switch g.Kind {
		case "longClick":
			_, err = d.c.Shell(ctx, d.info.ID, "uitest", "uiInput", "longClick", itoa(g.From.X), itoa(g.From.Y))
		case "swipe":
			_, err = d.c.Shell(ctx, d.info.ID, "uitest", "uiInput", "swipe",
				itoa(g.From.X), itoa(g.From.Y), itoa(g.To.X), itoa(g.To.Y), itoa(g.Speed))
		default:
			_, err = d.c.Shell(ctx, d.info.ID, "uitest", "uiInput", "click", itoa(g.From.X), itoa(g.From.Y))
		}
		if err != nil {
			return fmt.Errorf("harmony touch: %w", err)
		}
		return nil
	default:
		return fmt.Errorf("harmony touch %q: %w", a, driver.ErrUnsupported)
	}
}

// pictureToScreen maps a mirror picture point to screen pixels when casting.
func (d *Device) pictureToScreen(p screen.Point) screen.Point {
	d.mu.Lock()
	c := d.cast
	d.mu.Unlock()
	if c == nil {
		return p
	}
	vw, vh := c.Size()
	sw, sh := d.knownSize()
	if vw < 1 || vh < 1 || sw < 1 || sh < 1 || (vw == sw && vh == sh) {
		return p
	}
	x := (p.X*sw + vw/2) / vw
	y := (p.Y*sh + vh/2) / vh
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	if x >= sw {
		x = sw - 1
	}
	if y >= sh {
		y = sh - 1
	}
	return screen.Point{X: x, Y: y}
}

// Key implements driver.Device via uitest uiInput keyEvent.
// Recents is different: on this HarmonyOS NEXT phone, keyEvent 2210
// (KEYCODE_VIRTUAL_MULTITASK) prints No Error and leaves the screen
// unchanged. Recent tasks opens when a finger starts at the bottom edge,
// swipes up, and pauses before lifting. uinput can hold after the move;
// uitest swipe cannot.
func (d *Device) Key(ctx context.Context, k driver.Key) error {
	if err := d.acting(ctx); err != nil {
		return err
	}
	if k == driver.KeyRecents {
		return d.openRecents(ctx)
	}
	name, ok := keyName(k)
	if !ok {
		return fmt.Errorf("harmony key %q: %w", k, driver.ErrUnsupported)
	}
	_, err := d.c.Shell(ctx, d.info.ID, "uitest", "uiInput", "keyEvent", name)
	if err != nil {
		return fmt.Errorf("harmony key: %w", err)
	}
	return nil
}

// openRecents injects the gesture-navigation recent-tasks gesture:
// bottom-edge upward swipe, then hold. Verified on Mate 60 Pro
// (1260x2720): from the home screen and from an app, this opens RecentView.
func (d *Device) openRecents(ctx context.Context) error {
	w, h, err := d.screenSize(ctx)
	if err != nil {
		return fmt.Errorf("harmony recents: %w", err)
	}
	x, y1, y2 := recentsGesture(w, h)
	_, err = d.c.Shell(ctx, d.info.ID, "uinput", "-T", "-m",
		itoa(x), itoa(y1), itoa(x), itoa(y2), "-k", "800", "400")
	if err != nil {
		return fmt.Errorf("harmony recents: %w", err)
	}
	return nil
}

// recentsGesture returns bottom-center start and a point about 45% up the
// screen. Start is 10px above the bottom edge so it stays inside the
// gesture area without crossing the boundary uinput rejects.
func recentsGesture(w, h int) (x, yStart, yEnd int) {
	x = w / 2
	yStart = h - 10
	if yStart < 1 {
		yStart = 1
	}
	yEnd = h * 55 / 100
	if yEnd >= yStart {
		yEnd = yStart / 2
	}
	if yEnd < 0 {
		yEnd = 0
	}
	return x, yStart, yEnd
}

func keyName(k driver.Key) (string, bool) {
	switch k {
	case driver.KeyBack:
		return "Back", true
	case driver.KeyHome:
		return "Home", true
	case driver.KeyEnter:
		return "Enter", true
	case driver.KeyDelete:
		return "Delete", true
	case driver.KeyEscape:
		return "Esc", true
	case driver.KeyTab:
		return "Tab", true
	case driver.KeyRecents:
		// Handled by openRecents before keyName. Kept so callers that only
		// ask for the name still see the virtual multitask code.
		return "2210", true
	default:
		return "", false
	}
}

// Type implements driver.Device. Prefers focused-field text injection;
// falls back to inputText at screen center when needed. Verification is
// honest: when the focused field cannot be read back, TakeInputNote says
// so and the gateway reports text_verified=false.
func (d *Device) Type(ctx context.Context, text string, opt driver.TypeOptions) error {
	if err := d.acting(ctx); err != nil {
		return err
	}
	d.setInputNote("")
	prior, priorOK, hidden := d.readFocusedField(ctx)

	if !opt.Append {
		// Clear is best-effort: select-all is not universal on Harmony.
		// Sending the new text through uiInput text replaces when the
		// field was empty; otherwise the agent should clear first.
		_ = prior
	}

	var err error
	if priorOK && !hidden {
		_, err = d.c.Shell(ctx, d.info.ID, "uitest", "uiInput", "text", text)
	} else {
		// API 18+ focused text; older builds want inputText at a point.
		_, err = d.c.Shell(ctx, d.info.ID, "uitest", "uiInput", "text", text)
		if err != nil {
			w, h, _ := d.screenSize(ctx)
			x, y := w/2, h/2
			if x <= 0 {
				x, y = 1, 1
			}
			_, err = d.c.Shell(ctx, d.info.ID, "uitest", "uiInput", "inputText", itoa(x), itoa(y), text)
		}
	}
	if err != nil {
		return fmt.Errorf("harmony type: %w", err)
	}
	if opt.Submit {
		if err := d.Key(ctx, driver.KeyEnter); err != nil {
			return err
		}
	}
	d.verifyTyped(ctx, text, opt.Append, prior, priorOK, hidden)
	return nil
}

func (d *Device) verifyTyped(ctx context.Context, text string, append bool, prior string, priorOK, hidden bool) {
	if hidden {
		d.setInputNote(noteHidden)
		return
	}
	got, ok, hid := d.readFocusedField(ctx)
	if hid {
		d.setInputNote(noteHidden)
		return
	}
	if !ok {
		d.setInputNote(noteUnread)
		return
	}
	if append {
		if strings.Contains(got, text) {
			return
		}
		d.setInputNote(noteUnread)
		return
	}
	if got == text || strings.HasSuffix(got, text) {
		return
	}
	if priorOK && got == prior {
		d.setInputNote(noteUnread)
		return
	}
	d.setInputNote(noteUnread)
}

func (d *Device) readFocusedField(ctx context.Context) (text string, ok bool, hidden bool) {
	s, err := d.Observe(ctx, driver.ObserveOptions{})
	if err != nil || s == nil {
		return "", false, false
	}
	f, found := s.Focused()
	if !found {
		return "", false, false
	}
	if f.Has(screen.StatePassword) {
		return "", true, true
	}
	content := f.Content
	if content == "" {
		content = f.Label
	}
	return content, true, false
}

func itoa(n int) string { return strconv.Itoa(n) }

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
