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
