package webinspector

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestEnsureAwaitPromiseForcesTrue(t *testing.T) {
	msg := map[string]any{
		"id":     7,
		"method": "Runtime.evaluate",
		"params": map[string]any{
			"expression":    "(async () => 42)()",
			"returnByValue": true,
			"awaitPromise":  false,
		},
	}
	out := ensureAwaitPromise(msg)
	params := out["params"].(map[string]any)
	if params["awaitPromise"] != true {
		t.Fatalf("awaitPromise = %#v, want true", params["awaitPromise"])
	}
	// Original must stay unchanged.
	orig := msg["params"].(map[string]any)
	if orig["awaitPromise"] != false {
		t.Fatalf("original mutated: %#v", orig["awaitPromise"])
	}
	if params["expression"] != "(async () => 42)()" {
		t.Fatalf("expression lost: %#v", params["expression"])
	}
}

func TestEnsureAwaitPromiseCallFunctionOn(t *testing.T) {
	msg := map[string]any{
		"id":     3,
		"method": "Runtime.callFunctionOn",
		"params": map[string]any{"functionDeclaration": "async () => 1"},
	}
	out := ensureAwaitPromise(msg)
	params := out["params"].(map[string]any)
	if params["awaitPromise"] != true {
		t.Fatalf("awaitPromise = %#v, want true", params["awaitPromise"])
	}
}

func TestEnsureAwaitPromiseLeavesOtherMethods(t *testing.T) {
	msg := map[string]any{"id": 1, "method": "Runtime.getProperties", "params": map[string]any{"objectId": "1"}}
	out := ensureAwaitPromise(msg)
	if _, ok := out["params"].(map[string]any)["awaitPromise"]; ok {
		t.Fatalf("should not set awaitPromise on %#v", out)
	}
}

func TestCDPAwaitPromiseTimeoutDefaultAndEnv(t *testing.T) {
	t.Setenv(envCDPAwaitPromiseTimeoutSec, "")
	if got := cdpAwaitPromiseTimeout(); got != defaultCDPAwaitPromiseTimeout {
		t.Fatalf("default = %v, want %v", got, defaultCDPAwaitPromiseTimeout)
	}
	t.Setenv(envCDPAwaitPromiseTimeoutSec, "12")
	if got := cdpAwaitPromiseTimeout(); got != 12*time.Second {
		t.Fatalf("env 12 = %v", got)
	}
	t.Setenv(envCDPAwaitPromiseTimeoutSec, "0")
	if got := cdpAwaitPromiseTimeout(); got != defaultCDPAwaitPromiseTimeout {
		t.Fatalf("invalid 0 should fall back, got %v", got)
	}
	t.Setenv(envCDPAwaitPromiseTimeoutSec, "9999")
	if got := cdpAwaitPromiseTimeout(); got != 600*time.Second {
		t.Fatalf("cap = %v, want 600s", got)
	}
	_ = os.Unsetenv(envCDPAwaitPromiseTimeoutSec)
}

func TestFormatAwaitPromiseTimeoutErrorDistinguishesProbe(t *testing.T) {
	alive := formatAwaitPromiseTimeoutError(30*time.Second, true)
	if !strings.Contains(alive, "still responds") || !strings.Contains(alive, "30s") {
		t.Fatalf("alive message: %s", alive)
	}
	dead := formatAwaitPromiseTimeoutError(30*time.Second, false)
	if !strings.Contains(dead, "unresponsive") || !strings.Contains(dead, "/json/restart") {
		t.Fatalf("dead message: %s", dead)
	}
}

func TestRunEvaluateAwaitingPromiseResolvedValue(t *testing.T) {
	msg := map[string]any{
		"id":     11,
		"method": "Runtime.evaluate",
		"params": map[string]any{"expression": "(async () => 42)()", "awaitPromise": false},
	}
	var sawAwait bool
	wait := func(ctx context.Context, message map[string]any) (map[string]any, error) {
		params := message["params"].(map[string]any)
		if params["awaitPromise"] != true {
			t.Fatalf("waiter got awaitPromise=%#v", params["awaitPromise"])
		}
		sawAwait = true
		return map[string]any{
			"id": 11,
			"result": map[string]any{
				"result": map[string]any{"type": "number", "value": float64(42)},
			},
		}, nil
	}
	got, err := runEvaluateAwaitingPromise(context.Background(), 11, msg, time.Second, wait, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !sawAwait {
		t.Fatal("waiter not called")
	}
	result := got["result"].(map[string]any)["result"].(map[string]any)
	if result["value"] != float64(42) {
		t.Fatalf("got %#v", got)
	}
}

func TestRunEvaluateAwaitingPromiseRejected(t *testing.T) {
	msg := map[string]any{
		"id":     12,
		"method": "Runtime.evaluate",
		"params": map[string]any{"expression": "(async () => { throw new Error('boom') })()"},
	}
	wait := func(ctx context.Context, message map[string]any) (map[string]any, error) {
		return map[string]any{
			"id": 12,
			"result": map[string]any{
				"result": map[string]any{"type": "object", "subtype": "error", "description": "Error: boom"},
				"exceptionDetails": map[string]any{
					"text":      "Uncaught (in promise)",
					"exception": map[string]any{"description": "Error: boom"},
				},
			},
		}, nil
	}
	got, err := runEvaluateAwaitingPromise(context.Background(), 12, msg, time.Second, wait, nil)
	if err != nil {
		t.Fatal(err)
	}
	result := got["result"].(map[string]any)
	if result["exceptionDetails"] == nil {
		t.Fatalf("expected exceptionDetails, got %#v", got)
	}
	// Must not collapse to empty object result alone.
	if _, ok := result["result"].(map[string]any); !ok {
		t.Fatalf("missing result payload: %#v", got)
	}
}

func TestRunEvaluateAwaitingPromiseTimeoutPageResponsive(t *testing.T) {
	msg := map[string]any{
		"id":     13,
		"method": "Runtime.evaluate",
		"params": map[string]any{"expression": "(async () => { await new Promise(() => {}) })()"},
	}
	wait := func(ctx context.Context, message map[string]any) (map[string]any, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	probe := func(ctx context.Context) bool { return true }
	_, err := runEvaluateAwaitingPromise(context.Background(), 13, msg, 40*time.Millisecond, wait, probe)
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if !strings.Contains(err.Error(), "still responds") {
		t.Fatalf("want page-responsive timeout, got: %v", err)
	}
}

func TestRunEvaluateAwaitingPromiseTimeoutPageDead(t *testing.T) {
	msg := map[string]any{
		"id":     14,
		"method": "Runtime.evaluate",
		"params": map[string]any{"expression": "(async () => { await new Promise(() => {}) })()"},
	}
	wait := func(ctx context.Context, message map[string]any) (map[string]any, error) {
		<-ctx.Done()
		return nil, context.DeadlineExceeded
	}
	probe := func(ctx context.Context) bool { return false }
	_, err := runEvaluateAwaitingPromise(context.Background(), 14, msg, 40*time.Millisecond, wait, probe)
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if !strings.Contains(err.Error(), "unresponsive") {
		t.Fatalf("want page-dead timeout, got: %v", err)
	}
}

func TestRunEvaluateAwaitingPromiseSyncValueUnchanged(t *testing.T) {
	msg := map[string]any{
		"id":     15,
		"method": "Runtime.evaluate",
		"params": map[string]any{"expression": "1+1", "returnByValue": true},
	}
	wait := func(ctx context.Context, message map[string]any) (map[string]any, error) {
		// Even sync expressions get awaitPromise forced; WebKit returns immediately.
		if message["params"].(map[string]any)["awaitPromise"] != true {
			t.Fatal("expected awaitPromise forced for sync too")
		}
		return map[string]any{
			"id": 15,
			"result": map[string]any{
				"result": map[string]any{"type": "number", "value": float64(2)},
			},
		}, nil
	}
	got, err := runEvaluateAwaitingPromise(context.Background(), 15, msg, time.Second, wait, func(context.Context) bool {
		t.Fatal("probe should not run on success")
		return false
	})
	if err != nil {
		t.Fatal(err)
	}
	val := got["result"].(map[string]any)["result"].(map[string]any)["value"]
	if val != float64(2) {
		t.Fatalf("sync 1+1 => %#v", val)
	}
}

func TestRunEvaluateAwaitingPromiseSendErrorNotTimeout(t *testing.T) {
	msg := map[string]any{"id": 16, "method": "Runtime.evaluate", "params": map[string]any{"expression": "1"}}
	wait := func(ctx context.Context, message map[string]any) (map[string]any, error) {
		return nil, errors.New("upstream send failed")
	}
	_, err := runEvaluateAwaitingPromise(context.Background(), 16, msg, time.Second, wait, func(context.Context) bool {
		t.Fatal("probe should not run on send error")
		return false
	})
	if err == nil || !strings.Contains(err.Error(), "upstream send failed") {
		t.Fatalf("got %v", err)
	}
}

func TestIsPromiseEvaluateResult(t *testing.T) {
	empty := map[string]any{
		"result": map[string]any{
			"result": map[string]any{"type": "object", "className": "Object", "objectId": "1"},
		},
	}
	if isPromiseEvaluateResult(empty) {
		t.Fatal("plain object should not be promise")
	}
	promise := map[string]any{
		"result": map[string]any{
			"result": map[string]any{"type": "object", "subtype": "promise", "className": "Promise", "objectId": "p1"},
		},
	}
	if !isPromiseEvaluateResult(promise) {
		t.Fatal("expected promise detection")
	}
	if promiseObjectID(promise) != "p1" {
		t.Fatal(promiseObjectID(promise))
	}
}

func TestShouldAwaitCDPPromise(t *testing.T) {
	if !shouldAwaitCDPPromise("Runtime.evaluate") || !shouldAwaitCDPPromise("Runtime.callFunctionOn") {
		t.Fatal("expected true")
	}
	if shouldAwaitCDPPromise("Runtime.getProperties") {
		t.Fatal("expected false")
	}
}
