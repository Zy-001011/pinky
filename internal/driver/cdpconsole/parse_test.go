package cdpconsole

import (
	"testing"
	"time"

	"github.com/DIYgod/pinky/internal/driver"
)

func TestLineFromConsoleAPI(t *testing.T) {
	now := time.Date(2026, 11, 30, 16, 0, 0, 0, time.UTC)
	ev := map[string]any{
		"method": "Runtime.consoleAPICalled",
		"params": map[string]any{
			"type":      "log",
			"timestamp": float64(now.UnixMilli()),
			"args": []any{
				map[string]any{"type": "string", "value": "cart ready"},
			},
		},
	}
	l, ok := LineFromEvent(ev, now)
	if !ok || l.Text != "cart ready" || l.Level != driver.LevelInfo || l.Tag != "Console" {
		t.Fatalf("got ok=%v %+v", ok, l)
	}
	errEv := map[string]any{
		"method": "Runtime.consoleAPICalled",
		"params": map[string]any{
			"type": "error",
			"args": []any{map[string]any{"value": "boom"}},
		},
	}
	l, ok = LineFromEvent(errEv, now)
	if !ok || l.Level != driver.LevelError || l.Text != "error: boom" {
		t.Fatalf("error: ok=%v %+v", ok, l)
	}
}

func TestLineFromExceptionAndConsoleMessage(t *testing.T) {
	now := time.Now()
	l, ok := LineFromEvent(map[string]any{
		"method": "Runtime.exceptionThrown",
		"params": map[string]any{
			"exceptionDetails": map[string]any{
				"text":      "Uncaught",
				"exception": map[string]any{"description": "TypeError: x"},
			},
		},
	}, now)
	if !ok || l.Level != driver.LevelError || l.Tag != "Exception" || !contains(l.Text, "TypeError: x") {
		t.Fatalf("exception %+v %v", l, ok)
	}
	l, ok = LineFromEvent(map[string]any{
		"method": "Console.messageAdded",
		"params": map[string]any{
			"message": map[string]any{"level": "warning", "source": "javascript", "text": "deprecated"},
		},
	}, now)
	if !ok || l.Level != driver.LevelWarn || l.Text != "deprecated" || l.Tag != "javascript" {
		t.Fatalf("console message %+v %v", l, ok)
	}
	if _, ok := LineFromEvent(map[string]any{"method": "Runtime.executionContextCreated"}, now); ok {
		t.Fatal("non-console event became a line")
	}
}

func TestLineFromWrappedDispatch(t *testing.T) {
	inner := `{"method":"Runtime.consoleAPICalled","params":{"type":"log","args":[{"value":"hi"}]}}`
	l, ok := LineFromEvent(map[string]any{
		"method": "Target.receivedMessageFromTarget",
		"params": map[string]any{"message": inner},
	}, time.Now())
	if !ok || l.Text != "hi" {
		t.Fatalf("wrapped %+v %v", l, ok)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 || (len(s) > 0 && (stringIndex(s, sub) >= 0)))
}

func stringIndex(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
