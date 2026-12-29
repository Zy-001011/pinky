package remotepinky

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DIYgod/pinky/internal/driver"
)

func TestPersonSendsTheOtherComputersDeviceID(t *testing.T) {
	var got map[string]string
	var auth, method, path string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth, method, path = r.Header.Get("Authorization"), r.Method, r.URL.Path
		json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(ts.Close)
	raw, _ := DecodeID(EncodeID("iphone-13"))
	if err := Person(context.Background(), ts.URL+"/mcp", "secret-token", raw, PersonText, "你好", "", nil); err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer secret-token" || method != http.MethodPost || path != "/person" {
		t.Fatalf("auth %q method %q path %q", auth, method, path)
	}
	if got["device"] != "iphone-13" || got["action"] != "text" || got["text"] != "你好" {
		t.Fatalf("body %v", got)
	}
	if err := Person(context.Background(), ts.URL, "secret-token", raw, PersonKey, "", driver.KeyEnter, nil); err != nil {
		t.Fatal(err)
	}
	if got["key"] != "enter" || got["action"] != "key" {
		t.Fatalf("key body %v", got)
	}
}

func TestPersonOldPinkyAndErrors(t *testing.T) {
	status := http.StatusNotFound
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unknown device", status)
	}))
	t.Cleanup(ts.Close)
	ctx := context.Background()
	if err := Person(ctx, ts.URL, "tok", "iphone", PersonHandBack, "", "", nil); !errors.Is(err, ErrPersonUnsupported) {
		t.Fatalf("404: %v", err)
	}
	status = http.StatusUnprocessableEntity
	err := Person(ctx, ts.URL, "tok", "iphone", PersonHandBack, "", "", nil)
	if err == nil || errors.Is(err, ErrPersonUnsupported) || !strings.Contains(err.Error(), "unknown device") {
		t.Fatalf("422: %v", err)
	}
	if err := Person(ctx, ts.URL, "", "iphone", PersonHandBack, "", "", nil); err == nil {
		t.Fatal("no token succeeded")
	}
}
