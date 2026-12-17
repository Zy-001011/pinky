// Package applogstore keeps one app's native and frontend logs in Pinky's
// data folder, for three days, so the Tasks pane can tail a file instead
// of holding the only copy of the lines in memory.
package applogstore

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/DIYgod/pinky/internal/driver"
)

// DirName is the folder under Pinky's data directory.
const DirName = "app-logs"

// KeepFor is how long a log file is kept after it was last written, and
// how far back a dated file name is kept.
const KeepFor = 3 * 24 * time.Hour

const (
	fileMode = 0o600
	dirMode  = 0o700
	lineMax  = 16 << 10
)

// Store writes and tails per-app log files under Root.
type Store struct {
	root string
	mu   sync.Mutex
}

// Open creates (if needed) and returns a store at root.
func Open(root string) (*Store, error) {
	if root == "" {
		return nil, fmt.Errorf("applogstore: empty directory")
	}
	if err := os.MkdirAll(root, dirMode); err != nil {
		return nil, err
	}
	return &Store{root: root}, nil
}

// Root is the store's directory.
func (s *Store) Root() string { return s.root }

// MetaName is the sidecar next to an app's daily log files, holding the
// real package id and display name. Folder names themselves are sanitized
// and never end in a macOS bundle suffix such as .app.
const MetaName = "app.json"

// AppDir is the folder for one phone app's files.
func (s *Store) AppDir(deviceID, appID string) string {
	return s.resolveAppDir(deviceID, appID)
}

// File is the path of one day's file for a source.
func (s *Store) File(deviceID, appID string, source driver.LogSource, day time.Time) string {
	if day.IsZero() {
		day = time.Now()
	}
	name := source.Normalize().String() + "-" + day.In(time.Local).Format("2006-01-02") + ".log"
	return filepath.Join(s.AppDir(deviceID, appID), name)
}

// Append writes lines to today's file for that source, skipping a line
// that is an exact repeat of the one just written in this call. It
// creates the app folder when needed.
func (s *Store) Append(deviceID, appID string, source driver.LogSource, lines []driver.LogLine) error {
	if s == nil || deviceID == "" || appID == "" || len(lines) == 0 {
		return nil
	}
	src := source.Normalize()
	s.mu.Lock()
	defer s.mu.Unlock()
	path := s.File(deviceID, appID, src, time.Now())
	if err := os.MkdirAll(filepath.Dir(path), dirMode); err != nil {
		return err
	}
	s.writeMeta(filepath.Dir(path), appID, "")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, fileMode)
	if err != nil {
		return err
	}
	defer f.Close()
	var last string
	for _, l := range lines {
		text := FormatLine(l)
		if text == last {
			continue
		}
		if _, err := f.WriteString(text + "\n"); err != nil {
			return err
		}
		last = text
	}
	return nil
}

// Read returns the lines of source for that app, oldest first, from files
// still within KeepFor. When max is greater than zero, only the newest
// max lines are kept and dropped counts the older ones left out. A zero
// since keeps everything still on disk.
func (s *Store) Read(deviceID, appID string, source driver.LogSource, since time.Time, max int) (lines []driver.LogLine, dropped int, err error) {
	if s == nil || deviceID == "" || appID == "" {
		return nil, 0, nil
	}
	src := source.Normalize()
	dir := s.AppDir(deviceID, appID)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []driver.LogLine{}, 0, nil
		}
		return nil, 0, err
	}
	prefix := src.String() + "-"
	var paths []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ".log") {
			continue
		}
		paths = append(paths, filepath.Join(dir, name))
	}
	// ReadDir is already lexical, which matches 2006-01-02 file names.
	var out []driver.LogLine
	for _, path := range paths {
		got, err := readFile(path, since)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, got...)
	}
	if max > 0 && len(out) > max {
		dropped = len(out) - max
		out = out[dropped:]
	}
	if out == nil {
		out = []driver.LogLine{}
	}
	return out, dropped, nil
}

func readFile(path string, since time.Time) ([]driver.LogLine, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []driver.LogLine
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), lineMax+1024)
	for sc.Scan() {
		l, ok := ParseLine(sc.Text())
		if !ok {
			continue
		}
		if !since.IsZero() && l.Time.Before(since) {
			continue
		}
		out = append(out, l)
	}
	return out, sc.Err()
}

// Prune deletes log files whose name date or modification time is older
// than KeepFor before now, then removes empty app and phone folders.
func (s *Store) Prune(now time.Time) (int, error) {
	if s == nil {
		return 0, nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	cut := now.Add(-KeepFor)
	s.mu.Lock()
	defer s.mu.Unlock()
	removed := 0
	err := filepath.WalkDir(s.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if d.IsDir() || path == s.root {
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".log") {
			return nil
		}
		old := false
		if day, ok := fileDay(d.Name()); ok && day.Before(cut.In(time.Local).Truncate(24*time.Hour)) {
			old = true
		}
		if info, err := d.Info(); err == nil && info.ModTime().Before(cut) {
			old = true
		}
		if !old {
			return nil
		}
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		removed++
		return nil
	})
	if err != nil {
		return removed, err
	}
	_ = pruneEmpty(s.root)
	return removed, nil
}

func fileDay(name string) (time.Time, bool) {
	// native-2006-01-02.log or frontend-2006-01-02.log
	base := strings.TrimSuffix(name, ".log")
	i := strings.LastIndexByte(base, '-')
	if i < 0 || i+1+10 > len(base) {
		// dates have two dashes: 2006-01-02, so cut at the start of the year.
		return time.Time{}, false
	}
	// Find YYYY-MM-DD at the end.
	if len(base) < 10 {
		return time.Time{}, false
	}
	day, err := time.ParseInLocation("2006-01-02", base[len(base)-10:], time.Local)
	if err != nil {
		return time.Time{}, false
	}
	return day, true
}

func pruneEmpty(root string) error {
	// Deepest first: app dirs, then device dirs.
	var dirs []string
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() || path == root {
			return nil
		}
		dirs = append(dirs, path)
		return nil
	})
	for i := len(dirs) - 1; i >= 0; i-- {
		_ = os.Remove(dirs[i]) // only succeeds when empty
	}
	return nil
}

// FormatLine is one stored line: RFC3339 time, pid, level letter, tag, text.
func FormatLine(l driver.LogLine) string {
	ts := l.Time.In(time.Local).Format("2006-01-02T15:04:05.000Z07:00")
	if l.Time.IsZero() {
		ts = time.Now().In(time.Local).Format("2006-01-02T15:04:05.000Z07:00")
	}
	tag := l.Tag
	if tag == "" {
		tag = "-"
	}
	text := l.Text
	if len(text) > lineMax {
		text = text[:lineMax]
	}
	return fmt.Sprintf("%s %d %s %s: %s", ts, l.PID, l.Level.Letter(), tag, text)
}

// ParseLine reads a line FormatLine wrote.
func ParseLine(s string) (driver.LogLine, bool) {
	s = strings.TrimRight(s, "\n\r")
	if s == "" || strings.HasPrefix(s, "#") {
		return driver.LogLine{}, false
	}
	// time pid letter tag: text — time has no spaces (RFC3339 with offset).
	timeEnd := strings.IndexByte(s, ' ')
	if timeEnd < 0 {
		return driver.LogLine{}, false
	}
	ts, err := time.Parse(time.RFC3339Nano, s[:timeEnd])
	if err != nil {
		ts, err = time.ParseInLocation("2006-01-02T15:04:05.000Z07:00", s[:timeEnd], time.Local)
		if err != nil {
			return driver.LogLine{}, false
		}
	}
	rest := strings.TrimLeft(s[timeEnd+1:], " ")
	pidEnd := strings.IndexByte(rest, ' ')
	if pidEnd < 0 {
		return driver.LogLine{}, false
	}
	pid, err := strconv.Atoi(rest[:pidEnd])
	if err != nil {
		return driver.LogLine{}, false
	}
	rest = strings.TrimLeft(rest[pidEnd+1:], " ")
	if rest == "" {
		return driver.LogLine{}, false
	}
	letterEnd := strings.IndexByte(rest, ' ')
	if letterEnd < 0 {
		return driver.LogLine{}, false
	}
	level := levelOf(rest[:letterEnd])
	rest = rest[letterEnd+1:]
	tag, text, ok := strings.Cut(rest, ": ")
	if !ok {
		tag, text, ok = strings.Cut(rest, ":")
		if !ok {
			return driver.LogLine{}, false
		}
	}
	return driver.LogLine{Time: ts, PID: pid, Level: level, Tag: tag, Text: text}, true
}

func levelOf(letter string) driver.LogLevel {
	switch letter {
	case "V":
		return driver.LevelVerbose
	case "D":
		return driver.LevelDebug
	case "I":
		return driver.LevelInfo
	case "W":
		return driver.LevelWarn
	case "E":
		return driver.LevelError
	case "F":
		return driver.LevelFatal
	}
	return driver.LevelInfo
}

// PathName turns a device or app id into a single folder name that Finder
// will open as a folder, not as a macOS bundle. Dots become underscores,
// and a trailing .app / .bundle / .framework / .plugin / .appex is
// rewritten so a package such as com.foo.bar.app becomes com_foo_bar_app.
func PathName(id string) string {
	return sanitize(id)
}

var bundleSuffixes = []string{".app", ".bundle", ".framework", ".plugin", ".appex"}

func sanitize(id string) string {
	return sanitizeID(id, true)
}

// sanitizeLegacy is the 95/96 folder name (dots kept). Used only to find
// and migrate older folders that are safe to open.
func sanitizeLegacy(id string) string {
	return sanitizeID(id, false)
}

func sanitizeID(id string, foldDots bool) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return "_"
	}
	if foldDots {
		lower := strings.ToLower(id)
		for {
			found := false
			for _, suf := range bundleSuffixes {
				if strings.HasSuffix(lower, suf) && len(id) > len(suf) {
					id = id[:len(id)-len(suf)] + "_" + suf[1:]
					lower = strings.ToLower(id)
					found = true
					break
				}
			}
			if !found {
				break
			}
		}
	}
	var b strings.Builder
	for _, r := range id {
		switch {
		case r == '.' && foldDots:
			b.WriteByte('_')
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '-' || r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), " .")
	if out == "" || out == "." || out == ".." {
		return "_"
	}
	if foldDots && isBundleName(out) {
		out = out + "_dir"
	}
	return out
}

func isBundleName(name string) bool {
	lower := strings.ToLower(name)
	for _, suf := range bundleSuffixes {
		if strings.HasSuffix(lower, suf) {
			return true
		}
	}
	return false
}

func (s *Store) resolveAppDir(deviceID, appID string) string {
	neu := filepath.Join(s.root, sanitize(deviceID), sanitize(appID))
	oldDev := sanitizeLegacy(deviceID)
	oldApp := sanitizeLegacy(appID)
	old := filepath.Join(s.root, oldDev, oldApp)
	if old == neu {
		return neu
	}
	if _, err := os.Stat(neu); err == nil {
		return neu
	}
	fi, err := os.Stat(old)
	if err != nil || !fi.IsDir() {
		return neu
	}
	if err := os.MkdirAll(filepath.Dir(neu), dirMode); err == nil {
		if err := os.Rename(old, neu); err == nil {
			return neu
		}
	}
	// A leftover Something.app folder is not returned: Finder would treat
	// it as a bundle. New writes go to the sanitized name instead.
	if isBundleName(filepath.Base(old)) {
		return neu
	}
	return old
}

type appMeta struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// SetAppInfo writes the real package id and display name into app.json
// in that app's folder.
func (s *Store) SetAppInfo(deviceID, appID, name string) error {
	if s == nil || deviceID == "" || appID == "" {
		return nil
	}
	dir := s.AppDir(deviceID, appID)
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return err
	}
	s.writeMeta(dir, appID, name)
	return nil
}

func (s *Store) writeMeta(dir, appID, name string) {
	path := filepath.Join(dir, MetaName)
	cur := appMeta{ID: appID, Name: name}
	if data, err := os.ReadFile(path); err == nil {
		var old appMeta
		if json.Unmarshal(data, &old) == nil {
			if old.ID == appID && (name == "" || old.Name == name) && (old.Name != "" || name == "") {
				return
			}
			if name == "" {
				cur.Name = old.Name
			}
		}
	}
	data, err := json.MarshalIndent(cur, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(path, append(data, '\n'), fileMode)

}
