package ios

import (
	"strings"
	"testing"

	"github.com/DIYgod/pinky/internal/screen"
)

func TestPanelPointOKRequiresSize(t *testing.T) {
	x, y, err := panelPointOK(screen.Point{X: 10, Y: 20}, screenInfo{})
	if err == nil || x != 0 || y != 0 {
		t.Fatalf("unknown size: %d,%d err=%v", x, y, err)
	}
	if !strings.Contains(err.Error(), "screen size unknown") {
		t.Fatalf("err = %v", err)
	}
	si := screenInfo{Width: 100, Height: 200}
	x, y, err = panelPointOK(screen.Point{X: 10, Y: 20}, si)
	if err != nil {
		t.Fatal(err)
	}
	wantX, wantY := panelPoint(screen.Point{X: 10, Y: 20}, si)
	if x != wantX || y != wantY {
		t.Fatalf("got %d,%d want %d,%d", x, y, wantX, wantY)
	}
}
