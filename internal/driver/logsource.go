package driver

import (
	"strings"
)

// LogSource selects which of one app's lines the person wants to see.
// Empty and LogSourceNative are the app's own process log (Java/Kotlin,
// ObjC/Swift, logcat / os_log). LogSourceFrontend is that same app's
// WebView / JavaScript console lines, when they already appear in the
// process log. Pinky does not invent a second stream, and it does not
// attach Chrome DevTools or Safari Web Inspector.
type LogSource string

const (
	LogSourceNative    LogSource = "native"
	LogSourceFrontend  LogSource = "frontend"
)

// Normalize reports native when s is empty or unknown.
func (s LogSource) Normalize() LogSource {
	if s == LogSourceFrontend {
		return LogSourceFrontend
	}
	return LogSourceNative
}

// IsFrontendLog reports whether a line of the app's own process log is a
// WebView or JavaScript console message, not a native framework line.
//
// Android: Chromium / WebView CONSOLE(...) messages, CordovaLog, and a
// few well-known JS console tags. Ordinary chromium / WebView renderer
// noise is left out.
//
// iPhone: JavaScriptCore, a WebKit Console category, Cordova's logger,
// or a CONSOLE(...) message in the process log. console.log often goes
// only to Safari Web Inspector, which Pinky does not attach; those
// lines never appear here.
func IsFrontendLog(l LogLine) bool {
	tag := strings.ToLower(strings.TrimSpace(l.Tag))
	text := l.Text
	if hasConsoleMarker(text) {
		return true
	}
	if frontendTag(tag) {
		return true
	}
	// iPhone tags are often "subsystem:category".
	sub, cat, ok := strings.Cut(tag, ":")
	if ok && frontendSubsystem(sub, cat) {
		return true
	}
	return false
}

func hasConsoleMarker(text string) bool {
	u := strings.ToUpper(text)
	return strings.Contains(u, ":CONSOLE(") || strings.Contains(u, "[CONSOLE(") ||
		strings.Contains(u, " CONSOLE(") || strings.HasPrefix(u, "CONSOLE(")
}

func frontendTag(tag string) bool {
	switch tag {
	case "cordovalog", "cordova", "cdvlogger", "cdvwebviewengine",
		"console", "web console", "webviewconsole", "jsconsole",
		"javascriptcore", "webkit.javascriptcore":
		return true
	}
	if strings.Contains(tag, "javascriptcore") {
		return true
	}
	if strings.Contains(tag, "cordovalog") || strings.Contains(tag, "cdvlogger") {
		return true
	}
	return false
}

func frontendSubsystem(sub, cat string) bool {
	cat = strings.TrimSpace(cat)
	if frontendTag(sub) || frontendTag(cat) {
		return true
	}
	if strings.Contains(sub, "javascriptcore") {
		return true
	}
	if (strings.Contains(sub, "webkit") || sub == "com.apple.webkit") && isConsoleCategory(cat) {
		return true
	}
	return false
}

func isConsoleCategory(cat string) bool {
	switch cat {
	case "console", "js", "javascript", "webview":
		return true
	}
	return strings.Contains(cat, "console")
}

// Keep reports whether a line belongs to the requested source.
// Frontend keeps only JS / WebView console lines of the app. Native
// keeps the app's other process lines and leaves those console lines
// to Frontend, so the two pane buttons are a true split.
func (s LogSource) Keep(l LogLine) bool {
	front := IsFrontendLog(l)
	if s.Normalize() == LogSourceFrontend {
		return front
	}
	return !front
}

// FilterSource keeps the lines of src, in order.
func FilterSource(lines []LogLine, src LogSource) []LogLine {
	var out []LogLine
	for _, l := range lines {
		if src.Keep(l) {
			out = append(out, l)
		}
	}
	if out == nil {
		return []LogLine{}
	}
	return out
}

