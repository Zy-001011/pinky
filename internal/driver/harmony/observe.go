package harmony

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/screen"
)

const (
	remoteShot   = "/data/local/tmp/pinky-shot.jpg"
	remoteLayout = "/data/local/tmp/pinky-layout.json"
)

// Observe implements driver.Device: dumps the uitest layout tree and
// enriches it with lock / foreground hints when available.
func (d *Device) Observe(ctx context.Context, _ driver.ObserveOptions) (*screen.Screen, error) {
	if err := d.acting(ctx); err != nil {
		return nil, err
	}
	raw, err := d.dumpLayout(ctx)
	if err != nil {
		return nil, err
	}
	s, err := parseLayout(raw)
	if err != nil {
		return nil, fmt.Errorf("harmony observe: %w", err)
	}
	if s.Width > 0 && s.Height > 0 {
		d.rememberSize(s.Width, s.Height)
	} else if w, h, err := d.screenSize(ctx); err == nil {
		s.Width, s.Height = w, h
	}
	if locked, err := d.Locked(ctx); err == nil {
		s.Locked = locked
	}
	if app, err := foregroundApp(ctx, d.c, d.info.ID); err == nil {
		s.App = app
	}
	s.CapturedAt = time.Now()
	if s.Orientation == "" {
		if s.Width > 0 && s.Height > 0 && s.Width > s.Height {
			s.Orientation = "landscape"
		} else {
			s.Orientation = "portrait"
		}
	}
	return s, nil
}

func (d *Device) dumpLayout(ctx context.Context) ([]byte, error) {
	_, err := d.c.Shell(ctx, d.info.ID, "uitest", "dumpLayout", "-p", remoteLayout)
	if err != nil {
		return nil, fmt.Errorf("harmony dumpLayout: %w", err)
	}
	dir, err := os.MkdirTemp("", "pinky-harmony-layout-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	local := filepath.Join(dir, "layout.json")
	if err := d.c.FileRecv(ctx, d.info.ID, remoteLayout, local); err != nil {
		// Some hdc builds print the JSON on stdout of dumpLayout already.
		if out, shellErr := d.c.Shell(ctx, d.info.ID, "cat", remoteLayout); shellErr == nil && len(out) > 0 {
			return out, nil
		}
		return nil, fmt.Errorf("harmony dumpLayout recv: %w", err)
	}
	return os.ReadFile(local)
}

// Screenshot implements driver.Device via snapshot_display (preferred) or
// uitest screenCap.
func (d *Device) Screenshot(ctx context.Context) (image.Image, error) {
	if err := d.acting(ctx); err != nil {
		return nil, err
	}
	img, err := d.snapshot(ctx, remoteShot)
	if err != nil {
		alt := "/data/local/tmp/pinky-shot.png"
		if img2, err2 := d.screenCap(ctx, alt); err2 == nil {
			return img2, nil
		}
		return nil, err
	}
	return img, nil
}

func (d *Device) snapshot(ctx context.Context, remote string) (image.Image, error) {
	_, err := d.c.Shell(ctx, d.info.ID, "snapshot_display", "-f", remote)
	if err != nil {
		return nil, fmt.Errorf("harmony snapshot_display: %w", err)
	}
	return d.recvImage(ctx, remote)
}

func (d *Device) screenCap(ctx context.Context, remote string) (image.Image, error) {
	_, err := d.c.Shell(ctx, d.info.ID, "uitest", "screenCap", "-p", remote)
	if err != nil {
		return nil, fmt.Errorf("harmony screenCap: %w", err)
	}
	return d.recvImage(ctx, remote)
}

func (d *Device) recvImage(ctx context.Context, remote string) (image.Image, error) {
	dir, err := os.MkdirTemp("", "pinky-harmony-shot-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	local := filepath.Join(dir, filepath.Base(remote))
	if err := d.c.FileRecv(ctx, d.info.ID, remote, local); err != nil {
		return nil, fmt.Errorf("harmony screenshot recv: %w", err)
	}
	f, err := os.Open(local)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("harmony screenshot decode: %w", err)
	}
	b := img.Bounds()
	d.rememberSize(b.Dx(), b.Dy())
	return img, nil
}

// Stream implements driver.Device. Live H.264 comes from the Huawei-signed
// uitest screen-casting extension (HOScrcpy protocol) over hdc fport + gRPC.
// Pinky does not ship that proprietary .so; see findCastingExtension.
func (d *Device) Stream(ctx context.Context, opt driver.StreamOptions) (driver.Stream, error) {
	if err := d.acting(ctx); err != nil {
		return nil, err
	}
	d.mu.Lock()
	old := d.cast
	d.cast = nil
	d.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	return d.startCasting(ctx, opt)
}

// layout JSON shapes from uitest dumpLayout.
type layoutNode struct {
	Attributes map[string]any `json:"attributes"`
	Children   []layoutNode   `json:"children"`
}

func parseLayout(raw []byte) (*screen.Screen, error) {
	raw = bytesTrim(raw)
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, err
	}
	var root layoutNode
	if r, ok := top["root"]; ok {
		if err := json.Unmarshal(r, &root); err != nil {
			return nil, err
		}
	} else if err := json.Unmarshal(raw, &root); err != nil {
		return nil, err
	}
	s := &screen.Screen{}
	if b, ok := parseBounds(attrString(root.Attributes, "bounds")); ok {
		s.Width, s.Height = b.X+b.W, b.Y+b.H
	}
	var els []screen.Element
	walkLayout(&root, "", &els)
	s.Elements = els
	return s, nil
}

func walkLayout(n *layoutNode, path string, out *[]screen.Element) {
	typ := attrString(n.Attributes, "type")
	text := attrString(n.Attributes, "text")
	desc := attrString(n.Attributes, "description")
	id := firstNonEmpty(attrString(n.Attributes, "id"), attrString(n.Attributes, "key"))
	label := text
	if label == "" {
		label = desc
	}
	bounds, _ := parseBounds(attrString(n.Attributes, "bounds"))
	role := mapRole(typ)
	keep := label != "" || id != "" || role == screen.RoleButton || role == screen.RoleInput ||
		role == screen.RoleSwitch || role == screen.RoleCheckbox || role == screen.RoleList ||
		attrTruthy(n.Attributes, "clickable") || attrTruthy(n.Attributes, "scrollable") ||
		attrTruthy(n.Attributes, "focused")
	childPath := path
	if typ != "" {
		if childPath != "" {
			childPath += "/"
		}
		childPath += typ
		if id != "" {
			childPath += "#" + id
		}
	}
	if keep && (bounds.W > 0 || bounds.H > 0 || label != "" || id != "") {
		e := screen.Element{
			Role:   role,
			Label:  label,
			Bounds: bounds,
			Source: screen.SourceTree,
			Path:   path,
			ID:     id,
		}
		if role == screen.RoleInput {
			e.Content = text
			if desc != "" && text != desc {
				e.Hint = desc
			}
		}
		if attrTruthy(n.Attributes, "focused") {
			e.States = append(e.States, screen.StateFocused)
		}
		if attrTruthy(n.Attributes, "selected") {
			e.States = append(e.States, screen.StateSelected)
		}
		if attrTruthy(n.Attributes, "checked") {
			e.States = append(e.States, screen.StateChecked)
		}
		if attrTruthy(n.Attributes, "enabled") == false && hasAttr(n.Attributes, "enabled") {
			e.States = append(e.States, screen.StateDisabled)
		}
		if attrTruthy(n.Attributes, "scrollable") {
			e.States = append(e.States, screen.StateScrollable)
		}
		if strings.Contains(strings.ToLower(typ), "edit") || strings.Contains(strings.ToLower(typ), "textinput") || role == screen.RoleInput {
			e.States = append(e.States, screen.StateEditable)
		}
		if attrTruthy(n.Attributes, "password") || strings.Contains(strings.ToLower(typ), "password") {
			e.States = append(e.States, screen.StatePassword)
		}
		*out = append(*out, e)
	}
	for i := range n.Children {
		walkLayout(&n.Children[i], childPath, out)
	}
}

func mapRole(typ string) string {
	t := strings.ToLower(typ)
	switch {
	case strings.Contains(t, "button"):
		return screen.RoleButton
	case strings.Contains(t, "textinput"), strings.Contains(t, "edit"), strings.Contains(t, "textarea"), strings.Contains(t, "search"):
		return screen.RoleInput
	case strings.Contains(t, "image"), strings.Contains(t, "icon"):
		return screen.RoleImage
	case strings.Contains(t, "list"), strings.Contains(t, "grid"), strings.Contains(t, "scroll"):
		return screen.RoleList
	case strings.Contains(t, "switch"), strings.Contains(t, "toggle"):
		return screen.RoleSwitch
	case strings.Contains(t, "checkbox"), strings.Contains(t, "check"):
		return screen.RoleCheckbox
	case strings.Contains(t, "tab"):
		return screen.RoleTab
	case strings.Contains(t, "text"), strings.Contains(t, "span"), strings.Contains(t, "label"):
		return screen.RoleText
	case t == "" || t == "column" || t == "row" || t == "stack" || t == "flex" || t == "relativecontainer" || t == "root":
		return screen.RoleOther
	default:
		return screen.RoleOther
	}
}

var boundsRe = regexp.MustCompile(`\[(\d+),(\d+)\]\[(\d+),(\d+)\]`)

func parseBounds(s string) (screen.Rect, bool) {
	m := boundsRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return screen.Rect{}, false
	}
	l, _ := strconv.Atoi(m[1])
	t, _ := strconv.Atoi(m[2])
	r, _ := strconv.Atoi(m[3])
	b, _ := strconv.Atoi(m[4])
	if r < l || b < t {
		return screen.Rect{}, false
	}
	return screen.Rect{X: l, Y: t, W: r - l, H: b - t}, true
}

func attrString(attrs map[string]any, key string) string {
	if attrs == nil {
		return ""
	}
	v, ok := attrs[key]
	if !ok || v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatInt(int64(x), 10)
	case bool:
		if x {
			return "true"
		}
		return "false"
	case json.Number:
		return x.String()
	default:
		return fmt.Sprint(x)
	}
}

func hasAttr(attrs map[string]any, key string) bool {
	if attrs == nil {
		return false
	}
	_, ok := attrs[key]
	return ok
}

func attrTruthy(attrs map[string]any, key string) bool {
	s := strings.ToLower(strings.TrimSpace(attrString(attrs, key)))
	return s == "true" || s == "1" || s == "yes"
}

func bytesTrim(b []byte) []byte {
	return []byte(strings.TrimSpace(string(b)))
}

var displaySizeRe = regexp.MustCompile(`(?i)(?:resolution|active.*mode|display).*?(\d+)\s*[x×]\s*(\d+)`)

func probeDisplaySize(ctx context.Context, c *Client, id string) (int, int, error) {
	out, err := c.ShellText(ctx, id, "hidumper", "-s", "DisplayManagerService", "-a")
	if err == nil {
		if w, h, ok := parseDisplaySize(out); ok {
			return w, h, nil
		}
	}
	out, err = c.ShellText(ctx, id, "hidumper", "-s", "3301", "-a")
	if err == nil {
		if w, h, ok := parseDisplaySize(out); ok {
			return w, h, nil
		}
	}
	return 0, 0, fmt.Errorf("harmony: screen size unknown: %w", driver.ErrUnsupported)
}

func parseDisplaySize(s string) (int, int, bool) {
	m := displaySizeRe.FindStringSubmatch(s)
	if m == nil {
		// also try plain "width: 1260" / "height: 2720"
		var w, h int
		for _, line := range strings.Split(s, "\n") {
			l := strings.ToLower(strings.TrimSpace(line))
			if strings.Contains(l, "width") {
				if n := firstInt(l); n > w {
					w = n
				}
			}
			if strings.Contains(l, "height") {
				if n := firstInt(l); n > h {
					h = n
				}
			}
		}
		if w > 0 && h > 0 {
			return w, h, true
		}
		return 0, 0, false
	}
	w, _ := strconv.Atoi(m[1])
	h, _ := strconv.Atoi(m[2])
	return w, h, w > 0 && h > 0
}

var firstIntRe = regexp.MustCompile(`(\d{3,5})`)

func firstInt(s string) int {
	m := firstIntRe.FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}
