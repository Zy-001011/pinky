package android

import (
	"bufio"
	"context"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/driver/android/adb"
	"github.com/DIYgod/pinky/internal/driver/cdpconsole"
)

// WatchFrontendConsole implements driver.FrontendConsole: it attaches to
// the app's inspectable WebView via Chrome DevTools Protocol on
// webview_devtools_remote_<pid> (and chrome_devtools_remote for Chrome
// itself). It does not invent console lines. A release app without
// WebView.setWebContentsDebuggingEnabled(true) has no socket; the status
// says so.
func (d *Device) WatchFrontendConsole(ctx context.Context, app driver.App, emit func(driver.LogLine)) (driver.FrontendStatus, error) {
	if app.ID == "" {
		return driver.FrontendStatus{Reason: driver.FrontendNoWebView}, nil
	}
	pids, sockets, err := d.webViewSockets(ctx, app)
	if err != nil {
		return driver.FrontendStatus{}, err
	}
	if len(sockets) == 0 {
		reason := driver.FrontendNeedDebugging
		if len(pids) == 0 {
			reason = driver.FrontendNoWebView
		}
		return driver.FrontendStatus{Reason: reason}, nil
	}
	var wg sync.WaitGroup
	var attached int
	var first error
	for _, sock := range sockets {
		n, err := d.followDevTools(ctx, sock, emit, &wg)
		if err != nil && first == nil {
			first = err
		}
		attached += n
	}
	if attached == 0 {
		if first != nil {
			return driver.FrontendStatus{Reason: driver.FrontendNeedDebugging}, first
		}
		return driver.FrontendStatus{Reason: driver.FrontendNeedDebugging}, nil
	}
	go func() {
		<-ctx.Done()
		wg.Wait()
	}()
	return driver.FrontendStatus{Available: true}, nil
}

func (d *Device) webViewSockets(ctx context.Context, app driver.App) (pids []int, sockets []string, err error) {
	pidOut, err := d.client.Shell(ctx, d.info.ID, "pidof "+adb.Quote(app.ID))
	if err != nil {
		return nil, nil, wrapErr(err)
	}
	pids = parsePidof(string(pidOut))
	_, uid, uidErr := d.appUID(ctx, app)
	unixOut, err := d.client.Shell(ctx, d.info.ID, "cat /proc/net/unix")
	if err != nil {
		return pids, nil, wrapErr(err)
	}
	all := parseWebViewSockets(string(unixOut))
	want := map[int]bool{}
	for _, p := range pids {
		want[p] = true
	}
	if uidErr == nil && uid > 0 && len(all) > 0 {
		// Isolated WebView processes share the app's uid but not its pidof.
		more, _ := d.pidsOfUID(ctx, uid)
		for _, p := range more {
			want[p] = true
		}
	}
	seen := map[string]bool{}
	for _, s := range all {
		if len(want) > 0 && !want[s.pid] {
			continue
		}
		if !seen[s.abstract] {
			seen[s.abstract] = true
			sockets = append(sockets, s.abstract)
		}
	}
	if len(want) == 0 {
		// No running process: do not attach some other app's sockets.
		sockets = nil
	}
	return pids, sockets, nil
}

func (d *Device) pidsOfUID(ctx context.Context, uid int) ([]int, error) {
	out, err := d.client.Shell(ctx, d.info.ID, "toybox ps -A -o PID,UID 2>/dev/null || ps -A")
	if err != nil {
		return nil, err
	}
	return parsePSUIDs(string(out), uid), nil
}

type webSock struct {
	pid      int
	abstract string // localabstract:name
}

func parseWebViewSockets(table string) []webSock {
	var out []webSock
	sc := bufio.NewScanner(strings.NewReader(table))
	for sc.Scan() {
		line := sc.Text()
		name := unixAbstract(line)
		if name == "" {
			continue
		}
		pid := 0
		switch {
		case strings.HasPrefix(name, "webview_devtools_remote_"):
			pid, _ = strconv.Atoi(strings.TrimPrefix(name, "webview_devtools_remote_"))
		case strings.HasPrefix(name, "chrome_devtools_remote_"):
			pid, _ = strconv.Atoi(strings.TrimPrefix(name, "chrome_devtools_remote_"))
		case name == "chrome_devtools_remote" || name == "webview_devtools_remote":
			// Chrome's default socket has no pid suffix.
		default:
			continue
		}
		out = append(out, webSock{pid: pid, abstract: "localabstract:" + name})
	}
	return out
}

func unixAbstract(line string) string {
	// /proc/net/unix: ... Inode Path. An abstract name starts with @.
	i := strings.Index(line, "@/")
	if i < 0 {
		i = strings.Index(line, "@")
	}
	if i < 0 {
		return ""
	}
	name := strings.TrimSpace(line[i+1:])
	name = strings.TrimPrefix(name, "/")
	if j := strings.IndexByte(name, ' '); j >= 0 {
		name = name[:j]
	}
	return name
}

func parsePidof(s string) []int {
	var out []int
	for _, f := range strings.Fields(s) {
		n, err := strconv.Atoi(f)
		if err == nil && n > 0 {
			out = append(out, n)
		}
	}
	return out
}

func parsePSUIDs(s string, uid int) []int {
	var out []int
	sc := bufio.NewScanner(strings.NewReader(s))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		// PID UID ... or USER PID ... — accept a line that has uid and a pid.
		var pid, u int
		var gotP, gotU bool
		for _, f := range fields {
			n, err := strconv.Atoi(f)
			if err != nil {
				continue
			}
			if !gotP {
				pid, gotP = n, true
				continue
			}
			if !gotU {
				u, gotU = n, true
			}
		}
		if gotP && gotU && u == uid && pid > 0 {
			out = append(out, pid)
		}
	}
	return out
}

func (d *Device) followDevTools(ctx context.Context, service string, emit func(driver.LogLine), wg *sync.WaitGroup) (int, error) {
	conn, err := d.client.Dial(ctx, d.info.ID, service)
	if err != nil {
		return 0, err
	}
	targets, err := cdpconsole.ListTargets(conn, "localhost")
	conn.Close()
	if err != nil {
		return 0, err
	}
	n := 0
	for _, t := range targets {
		if t.Type != "" && t.Type != "page" && t.Type != "webview" && t.Type != "iframe" && t.Type != "worker" {
			continue
		}
		path := cdpconsole.SocketPath(t)
		c, err := d.client.Dial(ctx, d.info.ID, service)
		if err != nil {
			continue
		}
		if err := cdpconsole.UpgradeWebSocket(c, path, "localhost"); err != nil {
			c.Close()
			continue
		}
		if err := enableConsole(c); err != nil {
			c.Close()
			continue
		}
		n++
		wg.Add(1)
		go func(conn net.Conn) {
			defer wg.Done()
			defer conn.Close()
			readConsole(ctx, conn, emit)
		}(c)
	}
	return n, nil
}

func enableConsole(conn net.Conn) error {
	cmds := []map[string]any{
		{"id": 1, "method": "Runtime.enable", "params": map[string]any{}},
		{"id": 2, "method": "Log.enable", "params": map[string]any{}},
		{"id": 3, "method": "Console.enable", "params": map[string]any{}},
	}
	for _, c := range cmds {
		if err := cdpconsole.WriteJSON(conn, c); err != nil {
			return err
		}
	}
	return nil
}

func readConsole(ctx context.Context, conn net.Conn, emit func(driver.LogLine)) {
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	for {
		if err := ctx.Err(); err != nil {
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(30 * time.Second))
		ev, err := cdpconsole.ReadEvent(conn)
		if err != nil {
			if err == io.EOF || ctx.Err() != nil {
				return
			}
			// A timeout is a chance to notice cancel.
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return
		}
		l, ok := cdpconsole.LineFromEvent(ev, time.Now())
		if !ok {
			continue
		}
		if emit != nil {
			emit(l)
		}
	}
}
