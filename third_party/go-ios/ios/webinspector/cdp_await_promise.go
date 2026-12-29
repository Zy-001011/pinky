package webinspector

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Default wait for Runtime.evaluate / Runtime.callFunctionOn when the
// expression returns a Promise. Clients that omit awaitPromise (or set it
// false) previously got a serialized Promise object — often "{}" — instead
// of the resolved value. Pinky forces awaitPromise and caps the wait.
const defaultCDPAwaitPromiseTimeout = 30 * time.Second

const envCDPAwaitPromiseTimeoutSec = "PINKY_IOS_CDP_AWAIT_PROMISE_TIMEOUT_SEC"

type evaluateWaiter func(ctx context.Context, message map[string]any) (map[string]any, error)

type pageProber func(ctx context.Context) bool

func cdpAwaitPromiseTimeout() time.Duration {
	raw := strings.TrimSpace(os.Getenv(envCDPAwaitPromiseTimeoutSec))
	if raw == "" {
		return defaultCDPAwaitPromiseTimeout
	}
	sec, err := strconv.Atoi(raw)
	if err != nil || sec < 1 {
		return defaultCDPAwaitPromiseTimeout
	}
	if sec > 600 {
		sec = 600
	}
	return time.Duration(sec) * time.Second
}

// ensureAwaitPromise returns a shallow copy of message whose params set
// awaitPromise to true. Other methods are returned unchanged.
func ensureAwaitPromise(message map[string]any) map[string]any {
	if message == nil {
		return message
	}
	method, _ := message["method"].(string)
	if method != "Runtime.evaluate" && method != "Runtime.callFunctionOn" {
		return message
	}
	out := make(map[string]any, len(message))
	for k, v := range message {
		out[k] = v
	}
	params, _ := message["params"].(map[string]any)
	copied := make(map[string]any, len(params)+1)
	for k, v := range params {
		copied[k] = v
	}
	copied["awaitPromise"] = true
	out["params"] = copied
	return out
}

func formatAwaitPromiseTimeoutError(timeout time.Duration, pageResponsive bool) string {
	sec := timeout.Seconds()
	if pageResponsive {
		return fmt.Sprintf(
			"Runtime.evaluate/callFunctionOn awaitPromise timed out after %.0fs: the awaited code did not finish in time, but the page still responds to a sync probe (1+1). The Promise is still pending or the wait is stuck inside that expression — not a dead debug session.",
			sec,
		)
	}
	return fmt.Sprintf(
		"Runtime.evaluate/callFunctionOn awaitPromise timed out after %.0fs: the page also failed a sync probe (1+1), so the page or web inspector session itself looks unresponsive. Try POST/PUT /json/restart or reconnect the debug WebSocket.",
		sec,
	)
}

func isPromiseEvaluateResult(response map[string]any) bool {
	if response == nil {
		return false
	}
	result, _ := response["result"].(map[string]any)
	if result == nil {
		return false
	}
	remote, _ := result["result"].(map[string]any)
	if remote == nil {
		return false
	}
	subtype, _ := remote["subtype"].(string)
	if strings.EqualFold(subtype, "promise") {
		return true
	}
	className, _ := remote["className"].(string)
	return strings.EqualFold(className, "Promise")
}

func promiseObjectID(response map[string]any) string {
	result, _ := response["result"].(map[string]any)
	remote, _ := result["result"].(map[string]any)
	id, _ := remote["objectId"].(string)
	return id
}

// runEvaluateAwaitingPromise forces awaitPromise, waits up to timeout, and on
// deadline probes whether the page still answers a sync expression.
// wait and probe are injected so unit tests need no phone.
func runEvaluateAwaitingPromise(
	ctx context.Context,
	clientID int,
	message map[string]any,
	timeout time.Duration,
	wait evaluateWaiter,
	probe pageProber,
) (map[string]any, error) {
	if wait == nil {
		return nil, errors.New("evaluate waiter is nil")
	}
	if timeout <= 0 {
		timeout = defaultCDPAwaitPromiseTimeout
	}
	msg := ensureAwaitPromise(message)
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	response, err := wait(waitCtx, msg)
	if err == nil {
		if clientID != 0 && response != nil {
			response["id"] = clientID
		}
		return response, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	timedOut := errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(waitCtx.Err(), context.DeadlineExceeded) ||
		errors.Is(err, context.Canceled) && errors.Is(waitCtx.Err(), context.DeadlineExceeded)
	if !timedOut {
		return nil, err
	}
	pageAlive := false
	if probe != nil {
		pageAlive = probe(ctx)
	}
	return nil, errors.New(formatAwaitPromiseTimeoutError(timeout, pageAlive))
}

// replyEvaluateAwaitPromise runs the await-aware evaluate on a goroutine so
// forwardBrowserCommands can keep reading other CDP commands.
func (s *cdpPageSession) replyEvaluateAwaitPromise(ctx context.Context, clientID int, message map[string]any) {
	response, err := s.handleEvaluateAwaitPromise(ctx, clientID, message)
	if err != nil {
		response = cdpError(clientID, err)
	}
	_ = s.writeJSON(response)
}

func (s *cdpPageSession) handleEvaluateAwaitPromise(ctx context.Context, clientID int, message map[string]any) (map[string]any, error) {
	timeout := cdpAwaitPromiseTimeout()
	response, err := runEvaluateAwaitingPromise(ctx, clientID, message, timeout, s.sendInnerWaitDiscardOnTimeout, s.probePageResponsive)
	if err != nil {
		return nil, err
	}
	// Defense: if the target still returned a Promise object (awaitPromise
	// ignored), wait on Runtime.awaitPromise with the remaining budget.
	if !isPromiseEvaluateResult(response) {
		return response, nil
	}
	objectID := promiseObjectID(response)
	if objectID == "" {
		return nil, errors.New("Runtime.evaluate returned a Promise object without objectId; enable awaitPromise (Pinky forces it) or await in the expression")
	}
	awaitMsg := map[string]any{
		"id":     nextWIRID(),
		"method": "Runtime.awaitPromise",
		"params": map[string]any{
			"promiseObjectId": objectID,
			"returnByValue":   true,
			"generatePreview": true,
		},
	}
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	awaited, awaitErr := s.sendInnerWaitDiscardOnTimeout(waitCtx, awaitMsg)
	if awaitErr != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(awaitErr, context.DeadlineExceeded) || errors.Is(waitCtx.Err(), context.DeadlineExceeded) {
			return nil, errors.New(formatAwaitPromiseTimeoutError(timeout, s.probePageResponsive(ctx)))
		}
		return nil, awaitErr
	}
	if clientID != 0 && awaited != nil {
		awaited["id"] = clientID
	}
	return awaited, nil
}

func (s *cdpPageSession) probePageResponsive(ctx context.Context) bool {
	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	remote, err := s.evaluate(probeCtx, nextWIRID(), "1+1", true)
	if err != nil || remote == nil {
		return false
	}
	switch v := remote["value"].(type) {
	case float64:
		return v == 2
	case int:
		return v == 2
	case int64:
		return v == 2
	default:
		// Some bridges stringify numbers.
		return fmt.Sprint(remote["value"]) == "2"
	}
}

// sendInnerWaitDiscardOnTimeout is like sendInnerWait, but when the wait
// times out it keeps a discard sink for the request id so a late Promise
// resolution is not forwarded to the DevTools client as a stray response.
func (s *cdpPageSession) sendInnerWaitDiscardOnTimeout(ctx context.Context, message map[string]any) (map[string]any, error) {
	id, ok := numericInt(message["id"])
	if !ok || id == 0 {
		id = nextWIRID()
		message["id"] = id
	}
	ch := make(chan map[string]any, 1)
	s.pendingMu.Lock()
	if s.pending == nil {
		s.pending = make(map[int]chan map[string]any)
	}
	s.pending[id] = ch
	s.pendingMu.Unlock()

	finished := false
	defer func() {
		if finished {
			s.pendingMu.Lock()
			delete(s.pending, id)
			s.pendingMu.Unlock()
		}
	}()

	if err := s.sendInner(ctx, message); err != nil {
		finished = true
		return nil, err
	}
	select {
	case <-ctx.Done():
		// Leave a buffered discard channel so resolvePending still swallows
		// a late reply instead of writing it to the client WebSocket.
		discard := make(chan map[string]any, 1)
		s.pendingMu.Lock()
		s.pending[id] = discard
		s.pendingMu.Unlock()
		go func(discardID int, discardCh chan map[string]any) {
			select {
			case <-discardCh:
			case <-time.After(5 * time.Minute):
			}
			s.pendingMu.Lock()
			if s.pending[discardID] == discardCh {
				delete(s.pending, discardID)
			}
			s.pendingMu.Unlock()
		}(id, discard)
		return nil, ctx.Err()
	case response := <-ch:
		finished = true
		if errValue, ok := response["error"]; ok {
			return response, fmt.Errorf("cdp inner command error: %v", errValue)
		}
		return response, nil
	}
}

func shouldAwaitCDPPromise(method string) bool {
	return method == "Runtime.evaluate" || method == "Runtime.callFunctionOn"
}
