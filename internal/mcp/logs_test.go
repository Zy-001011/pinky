package mcp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DIYgod/pinky/internal/demo"
	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/gateway"
	"github.com/DIYgod/pinky/internal/policy"
)

type logDev struct {
	*demo.Device
	lines   []driver.LogLine
	stopped int
}

func (d *logDev) RuntimeLogs(_ context.Context, q driver.LogQuery) (driver.LogResult, error) {
	return d.appLines(q)
}

func (d *logDev) AppLogs(_ context.Context, q driver.LogQuery) (driver.LogResult, error) {
	if q.App.ID == "" {
		return driver.LogResult{}, driver.ErrNotFound
	}
	return d.appLines(q)
}

func (d *logDev) AppCrashes(context.Context, driver.LogQuery) ([]driver.CrashReport, error) {
	return nil, nil
}

func (d *logDev) DevBuild(context.Context, driver.App) (bool, error) { return false, nil }

func (d *logDev) ForegroundApp(context.Context) (driver.App, int, error) {
	return driver.App{ID: "com.dinely.app", Name: "Dinely"}, 42, nil
}

func (d *logDev) appLines(q driver.LogQuery) (driver.LogResult, error) {
	var kept []driver.LogLine
	for _, l := range d.lines {
		if q.Keep(l) {
			kept = append(kept, l)
		}
	}
	return driver.LogResult{Lines: kept, Live: d.Info().Platform == driver.IOS}, nil
}

func (d *logDev) StopRuntimeLogs() { d.stopped++ }

type logProv struct {
	platform driver.Platform
	dev      *logDev
}

func (p *logProv) Platform() driver.Platform { return p.platform }

func (p *logProv) List(context.Context) ([]driver.Info, error) {
	return []driver.Info{p.dev.Info()}, nil
}

func (p *logProv) Open(_ context.Context, id string) (driver.Device, error) {
	if p.dev.Info().ID != id {
		return nil, driver.ErrNotFound
	}
	return p.dev, nil
}

func newLogServer(t *testing.T) (*httptest.Server, *logDev, *gateway.Gateway) {
	t.Helper()
	core := demo.NewDevice("iphone", "Sam's iPhone", driver.IOS)
	dev := &logDev{Device: core, lines: []driver.LogLine{{
		Time: time.Unix(1_700_000_000, 0), PID: 1, Level: driver.LevelInfo,
		Tag: "kernel", Text: "syslog line from the iPhone",
	}}}
	g, err := gateway.New(gateway.Options{
		Providers:      []driver.Provider{&logProv{platform: driver.IOS, dev: dev}},
		Policy:         policy.Default(),
		TrustNewAgents: true,
		DataDir:        t.TempDir(),
		NoScreenshots:  true,
		SettleMax:      200 * time.Millisecond,
		PollInterval:   5 * time.Millisecond,
		MaxBlock:       2 * time.Second,
		DiscoverEvery:  20 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { g.Close() })
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(g.Devices()) == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(g.Devices()) != 1 {
		t.Fatal("the iPhone did not come online")
	}
	ts := httptest.NewServer(New(g, "test").HTTP("secret-token"))
	t.Cleanup(ts.Close)
	return ts, dev, g
}

func startLogTask(t *testing.T, g *gateway.Gateway) *gateway.Session {
	t.Helper()
	s := g.OpenSession(gateway.AgentInfo{Name: "Claude Code", Client: "test"})
	t.Cleanup(s.Close)
	res := s.Connect(context.Background(), gateway.ConnectRequest{Task: "Look at the log"})
	if res.IsError() {
		t.Fatalf("connect: %+v", res)
	}
	app := driver.App{ID: "com.dinely.app", Name: "Dinely"}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		data, _, err := g.ReadAppLogFile(context.Background(), "iphone", app, driver.LogSourceNative)
		if err == nil && strings.Contains(string(data), "syslog line from the iPhone") {
			return s
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("capture did not write the iPhone log after the task started")
	return s
}

func doLogs(t *testing.T, ts *httptest.Server, method, token, device string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, ts.URL+LogsPath+"?device="+device, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestHTTPLogsNeedsToken(t *testing.T) {
	ts, _, _ := newLogServer(t)
	for _, auth := range []string{"", "nope"} {
		resp := doLogs(t, ts, http.MethodGet, auth, "iphone")
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("token %q: status %d", auth, resp.StatusCode)
		}
	}
}

func TestHTTPLogsReadsTheIPhoneLog(t *testing.T) {
	ts, _, g := newLogServer(t)
	startLogTask(t, g)
	resp := doLogs(t, ts, http.MethodGet, "secret-token", "iphone")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("status %d %s", resp.StatusCode, body)
	}
	var res driver.LogResult
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		t.Fatal(err)
	}
	if !res.Live || len(res.Lines) != 1 || res.Lines[0].Text != "syslog line from the iPhone" {
		t.Fatalf("log %+v", res)
	}
	req, _ := http.NewRequest(http.MethodGet, ts.URL+PhonesPath, nil)
	req.Header.Set("Authorization", "Bearer secret-token")
	presp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer presp.Body.Close()
	var doc struct {
		Phones []struct {
			ID   string
			Logs bool
		} `json:"phones"`
	}
	if err := json.NewDecoder(presp.Body).Decode(&doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Phones) != 1 || !doc.Phones[0].Logs || doc.Phones[0].ID != "iphone" {
		t.Fatalf("phones %+v", doc.Phones)
	}
}

func TestHTTPLogsStopNeedsToken(t *testing.T) {
	ts, dev, _ := newLogServer(t)
	resp := doLogs(t, ts, http.MethodDelete, "", "iphone")
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status %d", resp.StatusCode)
	}
	resp = doLogs(t, ts, http.MethodDelete, "secret-token", "iphone")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if dev.stopped != 1 {
		t.Fatalf("stopped %d", dev.stopped)
	}
}

func TestHTTPLogFileReturnsTodaysFile(t *testing.T) {
	ts, _, g := newLogServer(t)
	startLogTask(t, g)
	req, err := http.NewRequest(http.MethodGet, ts.URL+FilePath+"?device=iphone&app=com.dinely.app", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer secret-token")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d %s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "syslog line from the iPhone") {
		t.Fatalf("file %q", body)
	}
}

func TestHTTPLogFileNeedsToken(t *testing.T) {
	ts, _, _ := newLogServer(t)
	req, err := http.NewRequest(http.MethodGet, ts.URL+FilePath+"?device=iphone", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status %d", resp.StatusCode)
	}
}
