package harmony

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/DIYgod/pinky/internal/driver"
)

func TestParseBundleList(t *testing.T) {
	apps := parseBundleList("ID: 100:\n\tcom.huawei.settings\n\tcom.example.demo\nnot a bundle\n")
	if len(apps) != 2 {
		t.Fatalf("%+v", apps)
	}
	if !apps[0].System || apps[1].System {
		t.Fatalf("%+v", apps)
	}
}

func TestLaunchAndApps(t *testing.T) {
	var launched string
	run := func(ctx context.Context, args ...string) ([]byte, []byte, error) {
		key := strings.Join(args, " ")
		switch {
		case strings.Contains(key, "bm dump -a"):
			return []byte("com.example.demo\ncom.huawei.settings\n"), nil, nil
		case strings.Contains(key, "bm dump -n"):
			return []byte(`"mainAbility": "EntryAbility"`), nil, nil
		case strings.Contains(key, "aa start"):
			launched = key
			return []byte("ok"), nil, nil
		default:
			return nil, []byte(key), errors.New("unexpected")
		}
	}
	d := newDevice(Config{Client: &Client{Run: run}}, testInfo())
	apps, err := d.Apps(context.Background())
	if err != nil || len(apps) != 2 {
		t.Fatalf("%v %v", apps, err)
	}
	if err := d.Launch(context.Background(), "com.example.demo"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(launched, "-b com.example.demo") || !strings.Contains(launched, "-a EntryAbility") {
		t.Fatalf("launched %q", launched)
	}
	if err := d.Launch(context.Background(), "missing-app-xyz"); !errors.Is(err, driver.ErrNotFound) {
		t.Fatalf("err %v", err)
	}
}

func TestParseForeground(t *testing.T) {
	a := parseForeground(`Mission ID #1 mission name #[#com.kuaishou.hmapp:kwai:EntryAbility]
        bundle name [com.kuaishou.hmapp]
        state #FOREGROUND`)
	if a.ID != "com.kuaishou.hmapp" {
		t.Fatalf("%+v", a)
	}
}
