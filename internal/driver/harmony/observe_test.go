package harmony

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/screen"
)

func TestParseLayout(t *testing.T) {
	raw := []byte(`{"root":{"attributes":{"type":"root","bounds":"[0,0][1080,2400]"},"children":[
		{"attributes":{"type":"Text","text":"设置","bounds":"[0,0][200,80]"},"children":[]},
		{"attributes":{"type":"Button","text":"确定","clickable":"true","bounds":"[100,200][300,280]"},"children":[]},
		{"attributes":{"type":"TextInput","text":"hello","focused":"true","bounds":"[40,600][1040,680]"},"children":[]}
	]}}`)
	s, err := parseLayout(raw)
	if err != nil {
		t.Fatal(err)
	}
	if s.Width != 1080 || s.Height != 2400 {
		t.Fatalf("size %dx%d", s.Width, s.Height)
	}
	if len(s.Elements) < 3 {
		t.Fatalf("els %d: %+v", len(s.Elements), s.Elements)
	}
	var foundBtn, foundInput bool
	for _, e := range s.Elements {
		if e.Role == screen.RoleButton && e.Label == "确定" {
			foundBtn = true
		}
		if e.Role == screen.RoleInput && e.Has(screen.StateFocused) && e.Content == "hello" {
			foundInput = true
		}
	}
	if !foundBtn || !foundInput {
		t.Fatalf("missing els: %+v", s.Elements)
	}
}

func TestParseBounds(t *testing.T) {
	r, ok := parseBounds("[10,20][110,220]")
	if !ok || r.X != 10 || r.Y != 20 || r.W != 100 || r.H != 200 {
		t.Fatalf("%+v %v", r, ok)
	}
}

func TestParseDisplaySize(t *testing.T) {
	w, h, ok := parseDisplaySize("Active mode: 1260x2720@120")
	if !ok || w != 1260 || h != 2720 {
		t.Fatalf("%d %d %v", w, h, ok)
	}
}

func testInfo() driver.Info {
	return driver.Info{ID: "HM1", Platform: driver.Harmony, State: driver.StateOnline, Backend: "hdc", Connection: "usb"}
}

func TestDeviceObserveScreenshotFake(t *testing.T) {
	layout := `{"root":{"attributes":{"type":"root","bounds":"[0,0][100,200]"},"children":[{"attributes":{"type":"Text","text":"Hi","bounds":"[0,0][50,20]"}}]}}`
	shot := minimalPNG()
	run := func(ctx context.Context, args ...string) ([]byte, []byte, error) {
		key := strings.Join(args, " ")
		switch {
		case strings.Contains(key, "dumpLayout"):
			return []byte("ok"), nil, nil
		case strings.Contains(key, "file recv") && strings.Contains(key, "layout"):
			local := args[len(args)-1]
			return nil, nil, os.WriteFile(local, []byte(layout), 0o644)
		case strings.Contains(key, "snapshot_display"):
			return []byte("ok"), nil, nil
		case strings.Contains(key, "file recv") && strings.Contains(key, "shot"):
			local := args[len(args)-1]
			_ = os.MkdirAll(filepath.Dir(local), 0o755)
			return nil, nil, os.WriteFile(local, shot, 0o644)
		case strings.Contains(key, "hidumper"):
			return []byte("screen state: on"), nil, nil
		case strings.Contains(key, "aa dump"):
			return []byte("mission name #[#com.example.app:entry:EntryAbility]\nbundle name [com.example.app]  state #FOREGROUND"), nil, nil
		default:
			return []byte(""), nil, nil
		}
	}
	d := newDevice(Config{Client: &Client{Run: run}}, testInfo())
	s, err := d.Observe(context.Background(), driver.ObserveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if s.Width != 100 || len(s.Elements) == 0 || s.App.ID != "com.example.app" {
		t.Fatalf("%+v", s)
	}
	img, err := d.Screenshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dx() < 1 {
		t.Fatalf("img %v", img.Bounds())
	}
	// Without a casting extension on this host, Stream must fail clearly
	// (not succeed, and not pretend screenshots are a live stream).
	if _, err := d.Stream(context.Background(), driver.StreamOptions{}); err == nil {
		t.Fatal("expected stream to fail without a casting extension")
	} else if !strings.Contains(err.Error(), "casting") && !strings.Contains(err.Error(), "HOScrcpy") && !strings.Contains(err.Error(), "PINKY_HARMONY") {
		// Fake hdc may make findOnDeviceCasting think a file exists; either
		// ErrNoCastingExtension or a push/start failure is fine.
		t.Logf("stream error (ok if it mentions extension/hdc): %v", err)
	}
}

func minimalPNG() []byte {
	return []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01, 0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53, 0xde, 0x00, 0x00, 0x00, 0x0c, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9c, 0x63, 0x60, 0x60, 0x60, 0x00, 0x00, 0x00, 0x04, 0x00, 0x01, 0xf6, 0x17, 0x38, 0x55, 0x00, 0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82}
}
