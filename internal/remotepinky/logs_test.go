package remotepinky

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/DIYgod/pinky/internal/driver"
)

func TestLogsRequiresTheAgentToken(t *testing.T) {
	var gotAuth, gotDevice, gotMethod, gotApp string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotDevice = r.URL.Query().Get("device")
		gotApp = r.URL.Query().Get("app")
		gotMethod = r.Method
		if r.Header.Get("Authorization") != "Bearer secret-token" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		json.NewEncoder(w).Encode(driver.LogResult{
			Lines: []driver.LogLine{{Text: "syslog line from the iPhone", Tag: "kernel"}},
			Live:  true,
		})
	}))
	t.Cleanup(ts.Close)
	ctx := context.Background()
	if _, err := Logs(ctx, ts.URL, "", "iphone", LogQuery{}, nil); err == nil {
		t.Fatal("logs without a token succeeded")
	}
	if _, err := Logs(ctx, ts.URL, "nope", "iphone", LogQuery{}, nil); err == nil {
		t.Fatal("logs with the wrong token succeeded")
	}
	res, err := Logs(ctx, ts.URL, "secret-token", "iphone", LogQuery{App: "com.dinely.app"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer secret-token" || gotDevice != "iphone" || gotApp != "com.dinely.app" || gotMethod != http.MethodGet {
		t.Fatalf("request auth=%q device=%q app=%q method=%q", gotAuth, gotDevice, gotApp, gotMethod)
	}
	if !res.Live || len(res.Lines) != 1 || res.Lines[0].Text != "syslog line from the iPhone" {
		t.Fatalf("log %+v", res)
	}
	if err := StopLogs(ctx, ts.URL, "secret-token", "iphone", nil); err != nil {
		t.Fatal(err)
	}
	if gotMethod != http.MethodDelete || gotDevice != "iphone" {
		t.Fatalf("stop method=%q device=%q", gotMethod, gotDevice)
	}
}

func TestLogsPassesFrontendSource(t *testing.T) {
	var gotSource, gotApp string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotSource = r.URL.Query().Get("source")
		gotApp = r.URL.Query().Get("app")
		json.NewEncoder(w).Encode(driver.LogResult{Lines: []driver.LogLine{{Tag: "chromium", Text: `[INFO:CONSOLE(1)] "hi"`}}})
	}))
	t.Cleanup(ts.Close)
	res, err := Logs(context.Background(), ts.URL, "secret-token", "iphone", LogQuery{App: "com.dinely.app", Source: driver.LogSourceFrontend}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if gotSource != "frontend" || gotApp != "com.dinely.app" {
		t.Fatalf("source=%q app=%q", gotSource, gotApp)
	}
	if len(res.Lines) != 1 {
		t.Fatalf("lines %+v", res.Lines)
	}
}

func TestFetchFileDownloadsTodaysFile(t *testing.T) {
	var gotPath, gotApp, gotSource, gotAuth string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotApp = r.URL.Query().Get("app")
		gotSource = r.URL.Query().Get("source")
		gotAuth = r.Header.Get("Authorization")
		if r.Header.Get("Authorization") != "Bearer secret-token" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Disposition", `attachment; filename="native-2026-11-30.log"`)
		w.Write([]byte("dinely only\n"))
	}))
	t.Cleanup(ts.Close)
	if _, _, err := FetchFile(context.Background(), ts.URL, "", "iphone", LogQuery{App: "com.dinely.app"}, nil); err == nil {
		t.Fatal("fetch without a token succeeded")
	}
	name, data, err := FetchFile(context.Background(), ts.URL, "secret-token", "iphone", LogQuery{App: "com.dinely.app"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/logs/file" || gotApp != "com.dinely.app" || gotSource != "" || gotAuth != "Bearer secret-token" {
		t.Fatalf("request path=%q app=%q source=%q auth=%q", gotPath, gotApp, gotSource, gotAuth)
	}
	if name != "native-2026-11-30.log" || string(data) != "dinely only\n" {
		t.Fatalf("file %q %q", name, data)
	}
}
