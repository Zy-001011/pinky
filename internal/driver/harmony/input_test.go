package harmony

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/screen"
)

func TestInputCommands(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	layoutHello := `{"root":{"attributes":{"bounds":"[0,0][100,200]"},"children":[{"attributes":{"type":"TextInput","text":"hello","focused":"true","bounds":"[0,0][100,40]"}}]}}`
	layoutEmpty := `{"root":{"attributes":{"bounds":"[0,0][100,200]"},"children":[{"attributes":{"type":"TextInput","text":"","focused":"true","bounds":"[0,0][100,40]"}}]}}`
	phase := 0
	run := func(ctx context.Context, args ...string) ([]byte, []byte, error) {
		key := strings.Join(args, " ")
		mu.Lock()
		calls = append(calls, key)
		mu.Unlock()
		switch {
		case strings.Contains(key, "dumpLayout"):
			return []byte("ok"), nil, nil
		case strings.Contains(key, "file recv") && strings.Contains(key, "layout"):
			local := args[len(args)-1]
			body := layoutEmpty
			if phase > 0 {
				body = layoutHello
			}
			phase++
			return nil, nil, writeFile(local, body)
		case strings.Contains(key, "hidumper"), strings.Contains(key, "aa dump"):
			return []byte(""), nil, nil
		default:
			return []byte("ok"), nil, nil
		}
	}
	d := newDevice(Config{Client: &Client{Run: run}}, testInfo())
	d.rememberSize(1080, 2400)
	ctx := context.Background()
	if err := d.Tap(ctx, screen.Point{X: 10, Y: 20}, driver.TapOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := d.Tap(ctx, screen.Point{X: 10, Y: 20}, driver.TapOptions{LongPress: true}); err != nil {
		t.Fatal(err)
	}
	if err := d.Swipe(ctx, screen.Point{X: 1, Y: 2}, screen.Point{X: 3, Y: 4}, 200*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := d.Key(ctx, driver.KeyHome); err != nil {
		t.Fatal(err)
	}
	if err := d.Key(ctx, driver.KeyDpadUp); err == nil {
		t.Fatal("expected unsupported key")
	}
	if err := d.Type(ctx, "hello", driver.TypeOptions{}); err != nil {
		t.Fatal(err)
	}
	// After type, verification should succeed (no note) because second dump has hello.
	if n := d.TakeInputNote(); n != "" {
		t.Fatalf("note %q", n)
	}
	mu.Lock()
	joined := strings.Join(calls, "\n")
	mu.Unlock()
	for _, want := range []string{"uiInput click 10 20", "uiInput longClick 10 20", "uiInput swipe", "uiInput keyEvent Home", "uiInput text hello"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %s", want, joined)
		}
	}
}

func TestTypeUnreadNote(t *testing.T) {
	run := func(ctx context.Context, args ...string) ([]byte, []byte, error) {
		key := strings.Join(args, " ")
		if strings.Contains(key, "dumpLayout") {
			return []byte("ok"), nil, nil
		}
		if strings.Contains(key, "file recv") && strings.Contains(key, "layout") {
			// No focused field → unread note.
			return nil, nil, writeFile(args[len(args)-1], `{"root":{"attributes":{"bounds":"[0,0][10,10]"},"children":[]}}`)
		}
		return []byte("ok"), nil, nil
	}
	d := newDevice(Config{Client: &Client{Run: run}}, testInfo())
	d.rememberSize(100, 200)
	if err := d.Type(context.Background(), "x", driver.TypeOptions{}); err != nil {
		t.Fatal(err)
	}
	if n := d.TakeInputNote(); n != noteUnread {
		t.Fatalf("note %q", n)
	}
}

func writeFile(path, body string) error {
	return os.WriteFile(path, []byte(body), 0o644)
}

func TestDecideTouchGesture(t *testing.T) {
	start := screen.Point{X: 100, Y: 200}
	click := decideTouchGesture(start, screen.Point{X: 105, Y: 203}, 50*time.Millisecond)
	if click.Kind != "click" {
		t.Fatalf("short stay: %+v", click)
	}
	long := decideTouchGesture(start, screen.Point{X: 102, Y: 201}, 800*time.Millisecond)
	if long.Kind != "longClick" {
		t.Fatalf("long stay: %+v", long)
	}
	end := screen.Point{X: 100, Y: 800}
	swipe := decideTouchGesture(start, end, 200*time.Millisecond)
	if swipe.Kind != "swipe" || swipe.From != start || swipe.To != end || swipe.Speed < 200 {
		t.Fatalf("swipe: %+v", swipe)
	}
}

func TestKeyNameRecentsUsesMultitaskCode(t *testing.T) {
	name, ok := keyName(driver.KeyRecents)
	if !ok || name != "2210" {
		t.Fatalf("KeyRecents = %q ok=%v, want 2210", name, ok)
	}
	back, ok := keyName(driver.KeyBack)
	if !ok || back != "Back" {
		t.Fatalf("Back = %q", back)
	}
	home, ok := keyName(driver.KeyHome)
	if !ok || home != "Home" {
		t.Fatalf("Home = %q", home)
	}
}

func TestRecentsGestureStartsAtBottomEdge(t *testing.T) {
	x, y1, y2 := recentsGesture(1260, 2720)
	if x != 630 || y1 != 2710 || y2 != 1496 {
		t.Fatalf("gesture = (%d,%d)->(%d,%d), want (630,2710)->(630,1496)", x, y1, x, y2)
	}
	if y2 >= y1 {
		t.Fatalf("end %d is not above start %d", y2, y1)
	}
}

func TestRecentsKeyUsesSwipeHoldNotKeyEvent(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	run := func(ctx context.Context, args ...string) ([]byte, []byte, error) {
		mu.Lock()
		calls = append(calls, strings.Join(args, " "))
		mu.Unlock()
		return []byte("ok"), nil, nil
	}
	d := newDevice(Config{Client: &Client{Run: run}}, testInfo())
	d.rememberSize(1260, 2720)
	if err := d.Key(context.Background(), driver.KeyRecents); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	joined := strings.Join(calls, "\n")
	mu.Unlock()
	if !strings.Contains(joined, "uinput -T -m 630 2710 630 1496 -k 800 400") {
		t.Fatalf("recents command missing swipe-hold:\n%s", joined)
	}
	if strings.Contains(joined, "keyEvent 2210") || strings.Contains(joined, "keyEvent Recent") {
		t.Fatalf("recents still sent a key event:\n%s", joined)
	}
}

func TestTouchEmitsSingleCommandOnUp(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	run := func(ctx context.Context, args ...string) ([]byte, []byte, error) {
		mu.Lock()
		calls = append(calls, strings.Join(args, " "))
		mu.Unlock()
		return []byte("ok"), nil, nil
	}
	d := newDevice(Config{Client: &Client{Run: run}}, testInfo())
	d.rememberSize(1080, 2400)
	ctx := context.Background()
	if err := d.Touch(ctx, driver.TouchDown, screen.Point{X: 10, Y: 20}); err != nil {
		t.Fatal(err)
	}
	if err := d.Touch(ctx, driver.TouchMove, screen.Point{X: 12, Y: 40}); err != nil {
		t.Fatal(err)
	}
	if err := d.Touch(ctx, driver.TouchMove, screen.Point{X: 14, Y: 200}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if len(calls) != 0 {
		t.Fatalf("down/move must not call hdc, got %v", calls)
	}
	mu.Unlock()
	if err := d.Touch(ctx, driver.TouchUp, screen.Point{X: 14, Y: 400}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 1 {
		t.Fatalf("want one hdc call on up, got %d: %v", len(calls), calls)
	}
	if !strings.Contains(calls[0], "uiInput swipe") {
		t.Fatalf("want swipe, got %s", calls[0])
	}
	if !strings.Contains(calls[0], "10 20 14 400") {
		t.Fatalf("swipe coords: %s", calls[0])
	}
}

func TestTouchClickOnTap(t *testing.T) {
	var calls []string
	run := func(ctx context.Context, args ...string) ([]byte, []byte, error) {
		calls = append(calls, strings.Join(args, " "))
		return []byte("ok"), nil, nil
	}
	d := newDevice(Config{Client: &Client{Run: run}}, testInfo())
	d.rememberSize(1080, 2400)
	ctx := context.Background()
	_ = d.Touch(ctx, driver.TouchDown, screen.Point{X: 50, Y: 60})
	_ = d.Touch(ctx, driver.TouchUp, screen.Point{X: 52, Y: 61})
	if len(calls) != 1 || !strings.Contains(calls[0], "uiInput click 50 60") {
		t.Fatalf("tap: %v", calls)
	}
}
