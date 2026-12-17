// Package cdpconsole turns Chrome DevTools and WebKit Inspector console
// events into log lines. It does not invent a stream: it only parses
// events a real inspector already sent.
package cdpconsole

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/DIYgod/pinky/internal/driver"
)

// LineFromEvent reports a console or exception line from a CDP or WebKit
// Inspector event. ok is false when the event is not a console message.
func LineFromEvent(event map[string]any, now time.Time) (driver.LogLine, bool) {
	if event == nil {
		return driver.LogLine{}, false
	}
	event = unwrap(event)
	method, _ := event["method"].(string)
	params, _ := event["params"].(map[string]any)
	switch method {
	case "Runtime.consoleAPICalled":
		return fromConsoleAPI(params, now)
	case "Runtime.exceptionThrown":
		return fromException(params, now)
	case "Log.entryAdded":
		return fromLogEntry(params, now)
	case "Console.messageAdded":
		return fromConsoleMessage(params, now)
	}
	// A wrapped Inspector dispatch: the inner JSON is a string.
	if inner, ok := dispatchMessage(event); ok {
		return LineFromEvent(inner, now)
	}
	return driver.LogLine{}, false
}

func unwrap(event map[string]any) map[string]any {
	if event == nil {
		return nil
	}
	if _, ok := event["method"].(string); ok {
		return event
	}
	if inner, ok := event["params"].(map[string]any); ok {
		if _, ok := inner["method"].(string); ok {
			return inner
		}
	}
	return event
}

func dispatchMessage(event map[string]any) (map[string]any, bool) {
	method, _ := event["method"].(string)
	if method != "Target.dispatchMessageToTarget" && method != "Inspector.inspect" &&
		method != "Target.receivedMessageFromTarget" {
		// WebKit sometimes puts the payload in WIRSocketDataKey already decoded.
		if raw, ok := event["WIRSocketDataKey"]; ok {
			return asMap(raw)
		}
		return nil, false
	}
	params, _ := event["params"].(map[string]any)
	if params == nil {
		return nil, false
	}
	return asMap(params["message"])
}

func asMap(v any) (map[string]any, bool) {
	switch x := v.(type) {
	case map[string]any:
		return x, true
	case string:
		var m map[string]any
		if err := json.Unmarshal([]byte(x), &m); err != nil {
			return nil, false
		}
		return m, true
	case []byte:
		var m map[string]any
		if err := json.Unmarshal(x, &m); err != nil {
			return nil, false
		}
		return m, true
	}
	return nil, false
}

func fromConsoleAPI(params map[string]any, now time.Time) (driver.LogLine, bool) {
	if params == nil {
		return driver.LogLine{}, false
	}
	typ, _ := params["type"].(string)
	args, _ := params["args"].([]any)
	text := joinRemote(args)
	if text == "" && typ == "" {
		return driver.LogLine{}, false
	}
	l := driver.LogLine{
		Time:  stamp(params, now),
		Level: levelFromConsole(typ),
		Tag:   "Console",
		Text:  text,
	}
	if typ != "" && typ != "log" {
		l.Text = typ + ": " + text
		if text == "" {
			l.Text = typ
		}
	}
	return l, true
}

func fromException(params map[string]any, now time.Time) (driver.LogLine, bool) {
	if params == nil {
		return driver.LogLine{}, false
	}
	det, _ := params["exceptionDetails"].(map[string]any)
	if det == nil {
		det = params
	}
	text, _ := det["text"].(string)
	if ex, ok := det["exception"].(map[string]any); ok {
		if d := remoteText(ex); d != "" {
			text = strings.TrimSpace(text + " " + d)
		}
	}
	if text == "" {
		return driver.LogLine{}, false
	}
	return driver.LogLine{Time: stamp(params, now), Level: driver.LevelError, Tag: "Exception", Text: text}, true
}

func fromLogEntry(params map[string]any, now time.Time) (driver.LogLine, bool) {
	if params == nil {
		return driver.LogLine{}, false
	}
	entry, _ := params["entry"].(map[string]any)
	if entry == nil {
		entry = params
	}
	text, _ := entry["text"].(string)
	if text == "" {
		return driver.LogLine{}, false
	}
	lvl, _ := entry["level"].(string)
	src, _ := entry["source"].(string)
	tag := "Log"
	if src != "" {
		tag = src
	}
	return driver.LogLine{Time: stamp(entry, now), Level: levelFromConsole(lvl), Tag: tag, Text: text}, true
}

func fromConsoleMessage(params map[string]any, now time.Time) (driver.LogLine, bool) {
	if params == nil {
		return driver.LogLine{}, false
	}
	msg, _ := params["message"].(map[string]any)
	if msg == nil {
		msg = params
	}
	text, _ := msg["text"].(string)
	if text == "" {
		if params, ok := msg["parameters"].([]any); ok {
			text = joinRemote(params)
		}
	}
	if text == "" {
		return driver.LogLine{}, false
	}
	lvl, _ := msg["level"].(string)
	src, _ := msg["source"].(string)
	tag := "Console"
	if src != "" {
		tag = src
	}
	return driver.LogLine{Time: stamp(msg, now), Level: levelFromConsole(lvl), Tag: tag, Text: text}, true
}

func stamp(m map[string]any, now time.Time) time.Time {
	if m == nil {
		return now
	}
	switch v := m["timestamp"].(type) {
	case float64:
		// CDP timestamps are milliseconds since the Unix epoch, or seconds
		// with a fraction; a value past year 2001 in ms is unambiguous.
		if v > 1e12 {
			return time.UnixMilli(int64(v))
		}
		if v > 1e9 {
			return time.Unix(0, int64(v*1e6))
		}
	case json.Number:
		f, err := v.Float64()
		if err == nil {
			return stamp(map[string]any{"timestamp": f}, now)
		}
	}
	if now.IsZero() {
		return time.Now()
	}
	return now
}

func levelFromConsole(typ string) driver.LogLevel {
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case "error", "assert", "trace":
		return driver.LevelError
	case "warning", "warn":
		return driver.LevelWarn
	case "info", "log", "dir", "dirxml", "table", "clear", "startGroup",
		"startGroupCollapsed", "endGroup", "verbose", "debug":
		if typ == "debug" || typ == "verbose" {
			return driver.LevelDebug
		}
		return driver.LevelInfo
	}
	return driver.LevelInfo
}

func joinRemote(args []any) string {
	var parts []string
	for _, a := range args {
		if m, ok := a.(map[string]any); ok {
			if s := remoteText(m); s != "" {
				parts = append(parts, s)
				continue
			}
		}
		parts = append(parts, fmt.Sprint(a))
	}
	return strings.Join(parts, " ")
}

func remoteText(m map[string]any) string {
	if m == nil {
		return ""
	}
	if v, ok := m["value"]; ok {
		switch x := v.(type) {
		case string:
			return x
		case nil:
			return "null"
		default:
			b, err := json.Marshal(v)
			if err != nil {
				return fmt.Sprint(v)
			}
			return string(b)
		}
	}
	if d, _ := m["description"].(string); d != "" {
		return d
	}
	return ""
}
