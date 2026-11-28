package gateway

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/DIYgod/pinky/internal/driver"
)

func TestRuntimeLogsRedacts(t *testing.T) {
	x := newExtraDev("pixel", "Pixel 9")
	x.runtime = []driver.LogLine{{
		Time: time.Unix(1_700_000_000, 0), PID: 12, Level: driver.LevelInfo,
		Tag: "App", Text: "sign-in password=s3cret-value bearer HelloWorld",
	}}
	g := newExtraGateway(t, x)
	res, err := g.RuntimeLogs(context.Background(), "pixel", driver.LogQuery{Max: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Lines) != 1 {
		t.Fatalf("lines %+v", res.Lines)
	}
	got := res.Lines[0].Text
	if strings.Contains(got, "s3cret") || strings.Contains(got, "HelloWorld") || !strings.Contains(got, "[redacted]") {
		t.Fatalf("line %q", got)
	}
	if _, err := g.RuntimeLogs(context.Background(), "missing", driver.LogQuery{}); !errors.Is(err, ErrUnknownDevice) {
		t.Fatalf("missing phone: %v", err)
	}
}

func TestReachLockDoesNotReadThePIN(t *testing.T) {
	x := newExtraDev("pixel", "Pixel 9")
	x.pin = "4711"
	var asked int
	g := newExtraGateway(t, x, func(o *Options) {
		o.PIN = func(context.Context, string) (string, error) {
			asked++
			return "4711", nil
		}
	})
	s, _ := connect(t, g, "Lunch")
	x.SetLocked(true)
	if err := g.ReachLock("pixel"); !errors.Is(err, driver.ErrPINNotEntered) {
		t.Fatalf("reach: %v", err)
	}
	if asked != 0 || len(x.entered) != 0 || x.reached != 1 {
		t.Fatalf("PIN asked %d, entered %d, reached %d", asked, len(x.entered), x.reached)
	}
	locked, _ := x.Locked(context.Background())
	if !locked {
		t.Fatal("reaching the pad unlocked the phone")
	}
	found := false
	for _, st := range taskSteps(g, s) {
		if strings.Contains(st.Text+st.Args, "4711") {
			t.Fatalf("the PIN is in history: %+v", st)
		}
		found = found || strings.Contains(st.Text, "passcode screen")
	}
	if !found {
		t.Fatalf("no reach step: %+v", taskSteps(g, s))
	}
}

func TestStopRuntimeLogs(t *testing.T) {
	x := newExtraDev("pixel", "Pixel 9")
	x.runtime = []driver.LogLine{{Text: "keep me"}}
	g := newExtraGateway(t, x)
	if _, err := g.RuntimeLogs(context.Background(), "pixel", driver.LogQuery{Max: 10}); err != nil {
		t.Fatal(err)
	}
	g.StopRuntimeLogs("pixel")
	x.mu.Lock()
	n, left := x.runtimeStopped, len(x.runtime)
	x.mu.Unlock()
	if n != 1 || left != 0 {
		t.Fatalf("stopped %d, lines left %d", n, left)
	}
}
