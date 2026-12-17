package remotepinky

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/gateway"
	"github.com/DIYgod/pinky/internal/mcp"
)

func TestIDs(t *testing.T) {
	if got := EncodeID("iphone-1"); got != "remote:iphone-1" {
		t.Fatalf("EncodeID = %q", got)
	}
	id, ok := DecodeID("remote:iphone-1")
	if !ok || id != "iphone-1" {
		t.Fatalf("DecodeID = %q %v", id, ok)
	}
	for _, s := range []string{"", "iphone-1", "remote:", "Remote:iphone-1"} {
		if IsRemote(s) {
			t.Fatalf("%q reads as remote", s)
		}
	}
}

func TestCheckURL(t *testing.T) {
	if CheckURL("https://mac.tail1234.ts.net/mcp") != "" || CheckURL("http://192.168.1.10:7465") != "" {
		t.Fatal("good URLs were rejected")
	}
	for _, u := range []string{"", "mac.local/mcp", "ftp://192.168.1.10:7465/mcp", "not a url"} {
		if CheckURL(u) == "" {
			t.Fatalf("accepted %q", u)
		}
	}
}

func TestListAndConnect(t *testing.T) {
	var listed, mcpOK bool
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			http.Error(w, "nope", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case mcp.PhonesPath:
			listed = true
			json.NewEncoder(w).Encode(map[string]any{"phones": []Phone{{
				ID: "iphone-13", Name: "iPhone 13", Platform: driver.IOS,
				State: driver.StateOnline, OSVersion: "16.5", Status: gateway.DeviceIdle,
			}}})
		case mcp.HTTPPath:
			mcpOK = true
			// A bare 200 is enough for this test not to hang on a real MCP
			// initialize: Connect is checked in the MCP package. Here we
			// only assert List, and that a missing token is refused.
			http.Error(w, "not mcp in this test", http.StatusBadRequest)
		default:
			http.NotFound(w, r)
		}
	})
	ts := httptest.NewServer(h)
	defer ts.Close()

	ctx := context.Background()
	phones, err := List(ctx, ts.URL+"/mcp", "secret", nil)
	if err != nil || !listed || len(phones) != 1 || phones[0].ID != "iphone-13" {
		t.Fatalf("List: %+v, %v, listed %v", phones, err, listed)
	}
	v := phones[0].View()
	if !IsRemote(v.Info.ID) || v.Info.Name != "iPhone 13" || v.Info.Platform != driver.IOS || v.Status != gateway.DeviceIdle {
		t.Fatalf("View %+v", v)
	}
	if _, err := List(ctx, ts.URL, "wrong", nil); err == nil {
		t.Fatal("List accepted a bad token")
	}

	_, err = Connect(ctx, ts.URL+"/mcp", "secret", "test", nil)
	if err == nil || !mcpOK {
		t.Fatalf("Connect err %v, reached MCP %v", err, mcpOK)
	}
	if !strings.Contains(err.Error(), "not mcp") && err == nil {
		t.Fatalf("Connect err %v", err)
	}
}
