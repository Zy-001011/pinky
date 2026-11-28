package ios

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/DIYgod/pinky/internal/driver"
	goios "github.com/danielpaulus/go-ios/ios"
	"github.com/danielpaulus/go-ios/ios/syslog"
)

// An iPhone keeps no log history a computer can read back (the same limit
// as an app's logs, docs/notes/app-logs.md). Runtime logs listen to
// syslog_relay, which the driver already uses, from the first time the
// person asks, and keep what arrives. A Simulator has no lockdown syslog.

const runtimeLogCap = 2000

var parseSyslog = syslog.Parser()

// runtimeLog is the lines syslog_relay has sent since Pinky started
// listening on one phone.
type runtimeLog struct {
	mu        sync.Mutex
	lines     []driver.LogLine
	from      time.Time
	err       error
	retryAt   time.Time
	cancel    context.CancelFunc
	listening bool
}

func (r *runtimeLog) stop() {
	r.mu.Lock()
	cancel := r.cancel
	r.cancel = nil
	r.listening = false
	r.lines = nil
	r.from = time.Time{}
	r.err = nil
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// listen starts the follower once. A failed connection is tried again
// after a few seconds, not on every refresh.
func (r *runtimeLog) listen(entry goios.DeviceEntry) {
	r.mu.Lock()
	if r.listening || time.Now().Before(r.retryAt) {
		r.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.listening = true
	r.cancel = cancel
	r.err = nil
	if r.from.IsZero() {
		r.from = time.Now()
	}
	r.mu.Unlock()
	go r.follow(ctx, entry)
}

func (r *runtimeLog) follow(ctx context.Context, entry goios.DeviceEntry) {
	defer func() {
		r.mu.Lock()
		r.listening = false
		r.mu.Unlock()
	}()
	c, err := syslog.New(entry)
	if err != nil {
		r.fail(err)
		return
	}
	defer c.Close()
	go func() {
		<-ctx.Done()
		c.Close()
	}()
	for {
		msg, err := c.ReadLogMessage()
		if err != nil {
			if ctx.Err() == nil {
				r.fail(err)
			}
			return
		}
		line := syslogLine(msg)
		r.mu.Lock()
		r.lines = append(r.lines, line)
		if len(r.lines) > runtimeLogCap {
			r.lines = append([]driver.LogLine(nil), r.lines[len(r.lines)-runtimeLogCap:]...)
		}
		r.mu.Unlock()
	}
}

func (r *runtimeLog) fail(err error) {
	r.mu.Lock()
	r.err = err
	r.retryAt = time.Now().Add(5 * time.Second)
	r.mu.Unlock()
}

func (r *runtimeLog) query(q driver.LogQuery) (driver.LogResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var kept []driver.LogLine
	for _, l := range r.lines {
		if !q.Since.IsZero() && l.Time.Before(q.Since) {
			continue
		}
		if q.Keep(l) {
			kept = append(kept, l)
		}
	}
	most := q.Max
	if most <= 0 || most > runtimeLogCap {
		most = runtimeLogCap
	}
	dropped := 0
	if len(kept) > most {
		dropped = len(kept) - most
		kept = kept[len(kept)-most:]
	}
	res := driver.LogResult{Lines: kept, Dropped: dropped, From: r.from, Live: !r.from.IsZero() || r.listening}
	if r.err != nil && len(kept) == 0 {
		return res, r.err
	}
	return res, nil
}

// syslogLine reads one syslog_relay line. A line the parser does not
// know is kept as text, so nothing the phone sent is dropped.
func syslogLine(raw string) driver.LogLine {
	raw = strings.TrimRight(raw, "\x00\r\n")
	e, err := parseSyslog(raw)
	if err != nil {
		return driver.LogLine{Level: driver.LevelInfo, Text: strings.TrimSpace(raw)}
	}
	pid, _ := strconv.Atoi(e.PID)
	t, _ := time.ParseInLocation("2006-01-02T15:04:05", e.Timestamp, time.Local)
	return driver.LogLine{Time: t, PID: pid, Level: syslogLevel(e.Level), Tag: e.Process, Text: e.Message}
}

func syslogLevel(s string) driver.LogLevel {
	switch strings.ToLower(s) {
	case "debug":
		return driver.LevelDebug
	case "info", "notice", "default":
		return driver.LevelInfo
	case "warning", "warn":
		return driver.LevelWarn
	case "error":
		return driver.LevelError
	case "fault", "critical", "emergency", "alert":
		return driver.LevelFatal
	default:
		return driver.LevelInfo
	}
}

func runtimeEntry(l *link) (goios.DeviceEntry, bool) {
	if l == nil {
		return goios.DeviceEntry{}, false
	}
	if !l.tunnelOnly && l.base.DeviceID != 0 {
		return l.base, true
	}
	if l.entry.DeviceID != 0 || l.entry.SupportsRsd() {
		return l.entry, true
	}
	return goios.DeviceEntry{}, false
}

// RuntimeLogs implements driver.RuntimeLogger. Lines are what syslog
// has sent since the first call; the phone has no older log to read.
func (d *Device) RuntimeLogs(ctx context.Context, q driver.LogQuery) (driver.LogResult, error) {
	entry, ok := runtimeEntry(d.cur())
	if !ok {
		return driver.LogResult{}, fmt.Errorf("runtime logs: %w", driver.ErrOffline)
	}
	d.rt.listen(entry)
	res, err := d.rt.query(q)
	if err != nil {
		return res, fmt.Errorf("runtime logs: %w", err)
	}
	return res, nil
}

// RuntimeLogs implements driver.RuntimeLogger. A Simulator's logs are on
// the Mac, not on a lockdown service.
func (d *WDADevice) RuntimeLogs(ctx context.Context, q driver.LogQuery) (driver.LogResult, error) {
	if d.entry.DeviceID == 0 {
		return driver.LogResult{}, fmt.Errorf("a Simulator's logs are on the Mac: %w", driver.ErrUnsupported)
	}
	d.rt.listen(d.entry)
	res, err := d.rt.query(q)
	if err != nil {
		return res, fmt.Errorf("runtime logs: %w", err)
	}
	return res, nil
}

// StopRuntimeLogs implements driver.RuntimeLogStopper: the syslog follow
// ends and the kept lines are dropped. The next RuntimeLogs starts again.
func (d *Device) StopRuntimeLogs() { d.rt.stop() }

// StopRuntimeLogs implements driver.RuntimeLogStopper.
func (d *WDADevice) StopRuntimeLogs() { d.rt.stop() }

var (
	_ driver.RuntimeLogger     = (*Device)(nil)
	_ driver.RuntimeLogger     = (*WDADevice)(nil)
	_ driver.RuntimeLogStopper = (*Device)(nil)
	_ driver.RuntimeLogStopper = (*WDADevice)(nil)
)
