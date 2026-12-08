package harmony

import (
	"context"
	"fmt"
	"strings"

	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/screen"
)

// Apps implements driver.Device via `bm dump -a`.
func (d *Device) Apps(ctx context.Context) ([]driver.App, error) {
	if err := d.acting(ctx); err != nil {
		return nil, err
	}
	out, err := d.c.ShellText(ctx, d.info.ID, "bm", "dump", "-a")
	if err != nil {
		return nil, fmt.Errorf("harmony apps: %w", err)
	}
	return parseBundleList(out), nil
}

func parseBundleList(s string) []driver.App {
	seen := map[string]bool{}
	var apps []driver.App
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "ID:") {
			continue
		}
		// Lines are typically "com.example.app" possibly indented.
		if !looksLikeBundle(line) {
			continue
		}
		if seen[line] {
			continue
		}
		seen[line] = true
		apps = append(apps, driver.App{
			ID:     line,
			Name:   line,
			System: isSystemBundle(line),
		})
	}
	return apps
}

func looksLikeBundle(s string) bool {
	if strings.Contains(s, " ") || !strings.Contains(s, ".") {
		return false
	}
	for _, r := range s {
		if !(r == '.' || r == '_' || r == '-' ||
			(r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')) {
			return false
		}
	}
	return true
}

func isSystemBundle(id string) bool {
	for _, p := range []string{
		"com.huawei.", "com.ohos.", "ohos.", "com.harmony.",
	} {
		if strings.HasPrefix(id, p) {
			return true
		}
	}
	return false
}

// Launch implements driver.Device. Accepts a bundle name, "bundle/Ability",
// or a display name matched against the installed list.
func (d *Device) Launch(ctx context.Context, app string) error {
	if err := d.acting(ctx); err != nil {
		return err
	}
	app = strings.TrimSpace(app)
	if app == "" {
		return fmt.Errorf("harmony launch: empty app: %w", driver.ErrNotFound)
	}
	bundle, ability := splitApp(app)
	if !looksLikeBundle(bundle) {
		resolved, err := d.resolveAppName(ctx, app)
		if err != nil {
			return err
		}
		bundle, ability = resolved, ""
	}
	if ability == "" {
		ability = guessAbility(ctx, d.c, d.info.ID, bundle)
	}
	_, err := d.c.Shell(ctx, d.info.ID, "aa", "start", "-a", ability, "-b", bundle)
	if err != nil {
		return fmt.Errorf("harmony launch %s: %w", bundle, err)
	}
	return nil
}

func splitApp(app string) (bundle, ability string) {
	if i := strings.LastIndex(app, "/"); i > 0 {
		return app[:i], app[i+1:]
	}
	if i := strings.LastIndex(app, ":"); i > 0 && looksLikeBundle(app[:i]) {
		return app[:i], app[i+1:]
	}
	return app, ""
}

func (d *Device) resolveAppName(ctx context.Context, name string) (string, error) {
	apps, err := d.Apps(ctx)
	if err != nil {
		return "", err
	}
	lower := strings.ToLower(name)
	var matches []driver.App
	for _, a := range apps {
		if strings.EqualFold(a.ID, name) || strings.EqualFold(a.Name, name) ||
			strings.Contains(strings.ToLower(a.ID), lower) || strings.Contains(strings.ToLower(a.Name), lower) {
			matches = append(matches, a)
		}
	}
	switch len(matches) {
	case 0:
		return "", fmt.Errorf("harmony launch %q: %w", name, driver.ErrNotFound)
	case 1:
		return matches[0].ID, nil
	default:
		return "", fmt.Errorf("harmony launch %q: %d apps match: %w", name, len(matches), driver.ErrNotFound)
	}
}

func guessAbility(ctx context.Context, c *Client, id, bundle string) string {
	out, err := c.ShellText(ctx, id, "bm", "dump", "-n", bundle)
	if err == nil {
		if a := findMainAbility(out); a != "" {
			return a
		}
	}
	return "EntryAbility"
}

func findMainAbility(dump string) string {
	// Prefer lines that look like mainAbility / EntryAbility.
	for _, cand := range []string{"EntryAbility", "MainAbility", "mainAbility"} {
		if strings.Contains(dump, cand) {
			return cand
		}
	}
	for _, line := range strings.Split(dump, "\n") {
		l := strings.TrimSpace(line)
		if strings.Contains(l, "ability") && strings.Contains(l, "name") {
			// "name": "EntryAbility" or abilityName=EntryAbility
			for _, part := range strings.FieldsFunc(l, func(r rune) bool {
				return r == '"' || r == '\'' || r == '=' || r == ':' || r == ',' || r == ' '
			}) {
				if strings.HasSuffix(part, "Ability") && part != "Ability" {
					return part
				}
			}
		}
	}
	return ""
}

func foregroundApp(ctx context.Context, c *Client, id string) (screen.App, error) {
	out, err := c.ShellText(ctx, id, "aa", "dump", "-l")
	if err != nil {
		return screen.App{}, err
	}
	return parseForeground(out), nil
}

func parseForeground(s string) screen.App {
	// mission name #[#bundle:module:Ability] or bundle name [com.x]
	var bundle, name string
	for _, line := range strings.Split(s, "\n") {
		l := strings.TrimSpace(line)
		if strings.Contains(l, "FOREGROUND") || strings.Contains(l, "mission name") || strings.Contains(l, "bundle name") {
			if b := between(l, "bundle name [", "]"); b != "" {
				bundle = b
			}
			if b := between(l, "app name [", "]"); b != "" {
				name = b
			}
			if i := strings.Index(l, "#[#"); i >= 0 {
				rest := l[i+3:]
				if j := strings.Index(rest, "]"); j >= 0 {
					parts := strings.Split(rest[:j], ":")
					if len(parts) > 0 && looksLikeBundle(parts[0]) {
						bundle = parts[0]
					}
				}
			}
		}
	}
	if bundle == "" {
		return screen.App{}
	}
	if name == "" {
		name = bundle
	}
	return screen.App{ID: bundle, Name: name}
}

func between(s, a, b string) string {
	i := strings.Index(s, a)
	if i < 0 {
		return ""
	}
	s = s[i+len(a):]
	j := strings.Index(s, b)
	if j < 0 {
		return ""
	}
	return s[:j]
}
