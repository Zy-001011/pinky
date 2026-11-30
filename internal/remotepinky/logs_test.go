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
	var gotAuth, gotDevice, gotMethod string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotDevice = r.URL.Query().Get("device")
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
	if _, err := Logs(ctx, ts.URL, "", "iphone", nil); err == nil {
		t.Fatal("logs without a token succeeded")
	}
	if _, err := Logs(ctx, ts.URL, "nope", "iphone", nil); err == nil {
		t.Fatal("logs with the wrong token succeeded")
	}
	res, err := Logs(ctx, ts.URL, "secret-token", "iphone", nil)
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer secret-token" || gotDevice != "iphone" || gotMethod != http.MethodGet {
		t.Fatalf("request auth=%q device=%q method=%q", gotAuth, gotDevice, gotMethod)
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
