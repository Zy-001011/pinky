package android

import (
	"context"
	"strconv"
	"strings"

	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/driver/android/adb"
)

// ForegroundApp implements driver.ForegroundApper: the package of the
// focused activity, from the same dumpsys window line Observe already
// reads, and its pid when pidof can tell (a restart gets a new pid;
// app logs still follow the package's uid).
func (d *Device) ForegroundApp(ctx context.Context) (driver.App, int, error) {
	out, err := d.client.Shell(ctx, d.info.ID, "dumpsys window displays | grep -E 'mFocusedApp='")
	if err != nil {
		return driver.App{}, 0, wrapErr(err)
	}
	pkg := parseFocusedApp(string(out))
	if pkg == "" {
		return driver.App{}, 0, nil
	}
	app := driver.App{ID: pkg, Name: pkg}
	if apps, err := d.Apps(ctx); err == nil {
		for _, a := range apps {
			if a.ID == pkg || a.Original().ID == pkg {
				app = a
				break
			}
		}
	}
	pid := d.pidOf(ctx, pkg)
	return app, pid, nil
}

func (d *Device) pidOf(ctx context.Context, pkg string) int {
	if pkg == "" {
		return 0
	}
	out, err := d.client.Shell(ctx, d.info.ID, "pidof "+adb.Quote(pkg))
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(out))
	if len(fields) == 0 {
		return 0
	}
	// pidof prints the newest pid last on some builds, first on others.
	// Prefer a positive integer; if several, take the last.
	var pid int
	for _, f := range fields {
		n, err := strconv.Atoi(f)
		if err == nil && n > 0 {
			pid = n
		}
	}
	return pid
}
