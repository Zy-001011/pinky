package gateway

import (
	"strings"
	"testing"

	"github.com/DIYgod/pinky/internal/screen"
)

func TestTypeTextVerified(t *testing.T) {
	if v := typeTextVerified(""); v == nil || !*v {
		t.Fatalf("empty note should be verified, got %+v", v)
	}
	if v := typeTextVerified("Pinky could not read the field back to check the text; look at the screen to be sure."); v == nil || *v {
		t.Fatalf("unread should be false, got %+v", v)
	}
	if v := typeTextVerified("The field hides its text, so Pinky could not check what was typed."); v == nil || *v {
		t.Fatalf("hidden should be false, got %+v", v)
	}
}

func TestSwipeLineDistanceDefaultMatchesLegacy(t *testing.T) {
	area := screen.Rect{X: 0, Y: 0, W: 100, H: 200}
	// Recreate the pre-98 line: 3/10 of the axis from the centre.
	c := area.Center()
	dy := area.H * 3 / 10
	wantFrom, wantTo := screen.Point{X: c.X, Y: c.Y + dy}, screen.Point{X: c.X, Y: c.Y - dy}
	gotFrom, gotTo := swipeLine(area, "up")
	if gotFrom != wantFrom || gotTo != wantTo {
		t.Fatalf("default up = %v → %v, want %v → %v", gotFrom, gotTo, wantFrom, wantTo)
	}
	from, to := swipeLineDistance(area, "up", 1)
	if from.Y-to.Y <= wantFrom.Y-wantTo.Y {
		t.Fatalf("distance 1 should travel farther than default: %v → %v vs %v → %v", from, to, wantFrom, wantTo)
	}
}

func TestLargeTargetNote(t *testing.T) {
	el := screen.Element{Bounds: screen.Rect{X: 0, Y: 0, W: 100, H: 200}}
	p := &prep{target: &el}
	after := &screen.Screen{Width: 100, Height: 200}
	note := largeTargetNote(p, after)
	if note == "" || !strings.Contains(note, "WebView") {
		t.Fatalf("full-screen target: %q", note)
	}
	small := screen.Element{Bounds: screen.Rect{X: 10, Y: 10, W: 20, H: 20}}
	if got := largeTargetNote(&prep{target: &small}, after); got != "" {
		t.Fatalf("small target: %q", got)
	}
}

func TestScreenLabelsDetectsMove(t *testing.T) {
	a := &screen.Screen{Elements: []screen.Element{{Role: screen.RoleText, Label: "one"}, {Role: screen.RoleText, Label: "two"}}}
	b := &screen.Screen{Elements: []screen.Element{{Role: screen.RoleText, Label: "two"}, {Role: screen.RoleText, Label: "three"}}}
	if screenLabels(a) == screenLabels(b) {
		t.Fatal("different labels should not match")
	}
	if screenLabels(a) != screenLabels(a) {
		t.Fatal("same screen should match")
	}
}
