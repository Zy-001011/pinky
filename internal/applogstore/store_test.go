package applogstore

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DIYgod/pinky/internal/driver"
)

func TestAppendReadAndPrune(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, DirName))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 30, 16, 0, 0, 0, time.Local)
	native := []driver.LogLine{{
		Time: now, PID: 100, Level: driver.LevelInfo, Tag: "App", Text: "opened the menu",
	}, {
		Time: now.Add(time.Second), PID: 100, Level: driver.LevelError, Tag: "App", Text: "password=s3cret",
	}}
	front := []driver.LogLine{{
		Time: now.Add(2 * time.Second), PID: 100, Level: driver.LevelInfo, Tag: "Console", Text: "cart ready",
	}}
	if err := s.Append("pixel-9", "com.dinely.app", driver.LogSourceNative, native); err != nil {
		t.Fatal(err)
	}
	if err := s.Append("pixel-9", "com.dinely.app", driver.LogSourceFrontend, front); err != nil {
		t.Fatal(err)
	}
	// A second append of the same last line is written to a new call (the
	// in-call dedup is all we do here); the pane still has a file.
	got, dropped, err := s.Read("pixel-9", "com.dinely.app", driver.LogSourceNative, time.Time{}, 0)
	if err != nil || dropped != 0 || len(got) != 2 || got[0].Text != "opened the menu" || got[1].PID != 100 {
		t.Fatalf("native %d dropped=%d err=%v: %+v", len(got), dropped, err, got)
	}
	if got, _, err = s.Read("pixel-9", "com.dinely.app", driver.LogSourceFrontend, time.Time{}, 0); err != nil || len(got) != 1 || got[0].Text != "cart ready" {
		t.Fatalf("frontend %+v %v", got, err)
	}
	// Max keeps the newest.
	got, dropped, err = s.Read("pixel-9", "com.dinely.app", driver.LogSourceNative, time.Time{}, 1)
	if err != nil || dropped != 1 || len(got) != 1 || got[0].Text != "password=s3cret" {
		t.Fatalf("max: %d dropped=%d %+v %v", len(got), dropped, got, err)
	}
	if s.AppDir("pixel-9", "com.dinely.app") == "" {
		t.Fatal("empty app dir")
	}

	// A file from four days ago is deleted; today's file stays.
	oldDay := now.AddDate(0, 0, -4)
	old := s.File("pixel-9", "com.dinely.app", driver.LogSourceNative, oldDay)
	if err := os.MkdirAll(filepath.Dir(old), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, []byte(FormatLine(driver.LogLine{Time: oldDay, PID: 1, Level: driver.LevelInfo, Tag: "Old", Text: "gone"})+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	past := oldDay.Add(time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	n, err := s.Prune(now)
	if err != nil || n < 1 {
		t.Fatalf("prune removed %d: %v", n, err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("old file still there: %v", err)
	}
	got, _, err = s.Read("pixel-9", "com.dinely.app", driver.LogSourceNative, time.Time{}, 0)
	if err != nil || len(got) != 2 {
		t.Fatalf("today's native lines after prune: %d %v", len(got), err)
	}
}

func TestFormatParseLine(t *testing.T) {
	l := driver.LogLine{
		Time:  time.Date(2026, 11, 30, 16, 11, 11, 123000000, time.Local),
		PID:   42,
		Level: driver.LevelWarn,
		Tag:   "WebView",
		Text:  `hello: world`,
	}
	s := FormatLine(l)
	got, ok := ParseLine(s)
	if !ok {
		t.Fatalf("parse %q", s)
	}
	if got.PID != 42 || got.Level != driver.LevelWarn || got.Tag != "WebView" || got.Text != "hello: world" {
		t.Fatalf("got %+v from %q", got, s)
	}
	if !got.Time.Equal(l.Time) {
		t.Fatalf("time %v want %v", got.Time, l.Time)
	}
	if _, ok := ParseLine(""); ok {
		t.Fatal("parsed empty")
	}
}

func TestSanitize(t *testing.T) {
	if got := sanitize(`pixel:9/../x`); got == ".." || got == "../x" || got == "" {
		t.Fatalf("sanitize %q", got)
	}
	if sanitize("com.dinely.app") != "com_dinely_app" {
		t.Fatalf("package id %q", sanitize("com.dinely.app"))
	}
	for _, id := range []string{"com.foo.bar.app", "Something.app", "Foo.bundle", "Bar.framework", "Plug.plugin", "Ext.appex", "Something.APP"} {
		got := PathName(id)
		if isBundleName(got) || strings.HasSuffix(strings.ToLower(got), ".app") {
			t.Fatalf("%q became bundle-like folder %q", id, got)
		}
		if got == id || got == "" || got == "." || got == ".." {
			t.Fatalf("%q became %q", id, got)
		}
	}
	if PathName("com.foo.bar.app") != "com_foo_bar_app" {
		t.Fatalf("com.foo.bar.app -> %q", PathName("com.foo.bar.app"))
	}
	if PathName("Something.app") != "Something_app" {
		t.Fatalf("Something.app -> %q", PathName("Something.app"))
	}
}

func TestTwoAppsHaveSeparateFiles(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), DirName))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := s.Append("pixel-9", "com.dinely.app", driver.LogSourceNative, []driver.LogLine{{
		Time: now, PID: 1, Level: driver.LevelInfo, Tag: "Dinely", Text: "dinely only",
	}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Append("pixel-9", "com.chatter.app", driver.LogSourceNative, []driver.LogLine{{
		Time: now, PID: 2, Level: driver.LevelInfo, Tag: "Chatter", Text: "chatter only",
	}}); err != nil {
		t.Fatal(err)
	}
	dinely := s.AppDir("pixel-9", "com.dinely.app")
	chatter := s.AppDir("pixel-9", "com.chatter.app")
	if dinely == chatter {
		t.Fatalf("apps share a folder: %s", dinely)
	}
	if s.File("pixel-9", "com.dinely.app", driver.LogSourceNative, now) == s.File("pixel-9", "com.chatter.app", driver.LogSourceNative, now) {
		t.Fatal("apps share a native file")
	}
	got, _, err := s.Read("pixel-9", "com.dinely.app", driver.LogSourceNative, time.Time{}, 0)
	if err != nil || len(got) != 1 || got[0].Text != "dinely only" {
		t.Fatalf("dinely %+v %v", got, err)
	}
	got, _, err = s.Read("pixel-9", "com.chatter.app", driver.LogSourceNative, time.Time{}, 0)
	if err != nil || len(got) != 1 || got[0].Text != "chatter only" {
		t.Fatalf("chatter %+v %v", got, err)
	}
}

func TestLegacyAppDirMigratesBundleName(t *testing.T) {
	root := filepath.Join(t.TempDir(), DirName)
	s, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	// A 95/96 folder named like the raw package, which Finder would treat
	// as a bundle.
	old := filepath.Join(root, sanitizeLegacy("pixel-9"), sanitizeLegacy("com.dinely.app"))
	if err := os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "native-2026-11-30.log"), []byte("old line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !isBundleName(filepath.Base(old)) {
		t.Fatalf("legacy name should look like a bundle: %s", old)
	}
	dir := s.AppDir("pixel-9", "com.dinely.app")
	if isBundleName(filepath.Base(dir)) {
		t.Fatalf("resolved dir is still a bundle: %s", dir)
	}
	if filepath.Base(dir) != "com_dinely_app" {
		t.Fatalf("dir %s", dir)
	}
	if _, err := os.Stat(filepath.Join(dir, "native-2026-11-30.log")); err != nil {
		t.Fatalf("legacy file was not moved: %v", err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("legacy bundle folder still present: %v", err)
	}
}

func TestSetAppInfoWritesSidecar(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), DirName))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetAppInfo("pixel-9", "com.dinely.app", "Dinely"); err != nil {
		t.Fatal(err)
	}
	dir := s.AppDir("pixel-9", "com.dinely.app")
	data, err := os.ReadFile(filepath.Join(dir, MetaName))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "com.dinely.app") || !strings.Contains(string(data), "Dinely") {
		t.Fatalf("meta %s", data)
	}
}
