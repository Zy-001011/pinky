package ui

import (
	"strings"
	"testing"
	"time"
)

func TestToastInputDroppedRateLimit(t *testing.T) {
	a := &app{}
	a.toastInputDropped("phone is offline")
	a.toastInputDropped("phone is offline")
	if len(a.toasts) != 1 {
		t.Fatalf("got %d toasts, want 1 (rate-limited)", len(a.toasts))
	}
	if !strings.Contains(a.toasts[0], "phone is offline") {
		t.Fatalf("toast %q", a.toasts[0])
	}
	a.lastInputDropToast = time.Now().Add(-3 * time.Second)
	a.toastInputDropped("too many inputs waiting")
	if len(a.toasts) != 2 {
		t.Fatalf("got %d toasts, want 2 after debounce window", len(a.toasts))
	}
}
