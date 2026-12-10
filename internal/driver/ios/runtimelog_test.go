package ios

import (
	"strings"
	"testing"
	"time"

	"github.com/DIYgod/pinky/internal/driver"
)

func TestSyslogLine(t *testing.T) {
	line := syslogLine("Jan  2 15:04:05 iPhone SpringBoard[123] <Notice>: hello world")
	if line.Tag != "SpringBoard" || line.PID != 123 || line.Level != driver.LevelInfo || line.Text != "hello world" {
		t.Fatalf("parsed %+v", line)
	}
	if line.Time.Month() != time.January || line.Time.Day() != 2 || line.Time.Hour() != 15 {
		t.Fatalf("time %s", line.Time)
	}
	warn := syslogLine("Jan  2 15:04:06 iPhone backboardd[40] <Error>: boom password=s3cret-value")
	if warn.Level != driver.LevelError || !strings.Contains(warn.Text, "password=s3cret-value") {
		t.Fatalf("error line %+v", warn)
	}
	odd := syslogLine("not a syslog line")
	if odd.Text != "not a syslog line" || odd.Level != driver.LevelInfo {
		t.Fatalf("kept %q", odd.Text)
	}
}

func TestRuntimeLogQuery(t *testing.T) {
	var r runtimeLog
	r.from = time.Now().Add(-time.Minute)
	r.lines = []driver.LogLine{
		{Tag: "SpringBoard", Level: driver.LevelInfo, Text: "one"},
		{Tag: "Pinky", Level: driver.LevelError, Text: "two"},
		{Tag: "backboardd", Level: driver.LevelDebug, Text: "three"},
	}
	res, err := r.query(driver.LogQuery{Filter: "two", Max: 10})
	if err != nil || len(res.Lines) != 1 || res.Lines[0].Text != "two" || !res.Live {
		t.Fatalf("filter %+v %v", res, err)
	}
	res, _ = r.query(driver.LogQuery{Level: driver.LevelError, Max: 10})
	if len(res.Lines) != 1 || res.Lines[0].Tag != "Pinky" {
		t.Fatalf("level %+v", res.Lines)
	}
}

func TestRuntimeLogStopDropsLines(t *testing.T) {
	var r runtimeLog
	r.listening = true
	r.lines = make([]driver.LogLine, runtimeLogCap)
	for i := range r.lines {
		r.lines[i].Text = "line"
	}
	stopped := false
	r.cancel = func() { stopped = true }
	r.stop()
	if r.listening || r.lines != nil || r.cancel != nil || !stopped {
		t.Fatalf("after stop: listening=%v lines=%d cancel=%v stopped=%v", r.listening, len(r.lines), r.cancel != nil, stopped)
	}
	res, err := r.query(driver.LogQuery{Max: 10})
	if err != nil || len(res.Lines) != 0 || res.Live {
		t.Fatalf("query after stop: %+v %v", res, err)
	}
}
