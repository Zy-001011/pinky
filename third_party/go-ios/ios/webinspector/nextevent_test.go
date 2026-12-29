package webinspector

import (
	"context"
	"testing"
	"time"
)

func TestNextEventPrefersCanceledContext(t *testing.T) {
	c := &Client{events: make(chan map[string]any, 8)}
	for i := 0; i < 4; i++ {
		c.events <- map[string]any{"i": i}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// Even with events queued, a cancelled session must not keep draining
	// them (that starved the next DevTools attach on :9222).
	for i := 0; i < 8; i++ {
		_, err := c.NextEvent(ctx)
		if err == nil {
			t.Fatalf("call %d: got event, want canceled", i)
		}
		if err != context.Canceled {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	if len(c.events) != 4 {
		t.Fatalf("events drained: left %d, want 4", len(c.events))
	}
}

func TestNextEventReturnsEventWhenLive(t *testing.T) {
	c := &Client{events: make(chan map[string]any, 1)}
	c.events <- map[string]any{"ok": true}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	ev, err := c.NextEvent(ctx)
	if err != nil || ev["ok"] != true {
		t.Fatalf("got %#v %v", ev, err)
	}
}
