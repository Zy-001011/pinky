package gateway

import (
	"strings"

	"github.com/DIYgod/pinky/internal/screen"
)

// typeTextVerified reports whether phone_type could confirm the field's
// text. Drivers set an input note when they could not check (no companion
// field read, old companion without FeatureSetTextFallback, hidden text);
// an empty note means a path that did verify (FeatureSetTextFallback or
// fieldCheck.after).
func typeTextVerified(inputNote string) *bool {
	v := true
	if strings.Contains(inputNote, "could not read the field back") ||
		strings.Contains(inputNote, "hides its text") {
		v = false
		return &v
	}
	return &v
}

// screenLabels is a compact signature of visible text, used to tell
// whether a swipe really advanced a list.
func screenLabels(s *screen.Screen) string {
	if s == nil {
		return ""
	}
	var b strings.Builder
	for _, e := range s.Elements {
		if e.Label == "" {
			continue
		}
		b.WriteString(e.Role)
		b.WriteByte('\t')
		b.WriteString(e.Label)
		b.WriteByte('\n')
	}
	return b.String()
}

// largeTargetNote warns when a tap landed on an element that covers most
// of the screen — often a WebView container. A settled result then does
// not mean the page's script received the tap.
func largeTargetNote(p *prep, after *screen.Screen) string {
	if p == nil || p.target == nil || after == nil || after.Width <= 0 || after.Height <= 0 {
		return ""
	}
	t := p.target
	if t.Bounds.W*t.Bounds.H*2 < after.Width*after.Height {
		return ""
	}
	return "This tap landed on an element that covers most of the screen (often a WebView container). " +
		"A settled result does not mean the page's script received the tap. " +
		"Confirm with a screenshot or OCR, and do not reuse this ref after the next observe."
}
