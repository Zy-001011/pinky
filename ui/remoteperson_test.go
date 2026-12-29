package ui

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/remotepinky"
	"github.com/DIYgod/pinky/internal/screen"
	"github.com/DIYgod/pinky/internal/secret"
	"github.com/DIYgod/pinky/ui/fakeapi"
)

type fakeRemoteInput struct{ keys []driver.Key }

func (f *fakeRemoteInput) Touch(driver.TouchAction, screen.Point) error { return nil }
func (f *fakeRemoteInput) Key(k driver.Key) error {
	f.keys = append(f.keys, k)
	return nil
}

func TestRemotePersonGoesToTheOtherPinky(t *testing.T) {
	ta := newTestApp(t, fakeapi.OnePhone)
	store := &secret.Memory{}
	ta.opt.Secrets = store
	if err := store.Save(secret.RemotePinkyTokenAccount, "tok-from-mac"); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []map[string]string
	status := http.StatusNoContent
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		body["auth"] = r.Header.Get("Authorization")
		mu.Lock()
		got = append(got, body)
		mu.Unlock()
		if status != http.StatusNoContent {
			http.Error(w, "404 page not found", status)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(ts.Close)
	ta.settings.RemotePinkyURL = ts.URL + "/mcp"
	id := remotepinky.EncodeID("iphone-13")

	if err := ta.personText(id, "hello"); err != nil {
		t.Fatal(err)
	}
	if err := ta.personHandBack(id); err != nil {
		t.Fatal(err)
	}
	if err := ta.personTakeOver(id); err != nil {
		t.Fatal(err)
	}
	stream := &fakeRemoteInput{}
	person := func(k driver.Key) func() error {
		return func() error { return ta.remotePerson(id, remotepinky.PersonKey, "", k) }
	}
	if err := sendRemoteOrAPIKey(ta.api, stream, id, driver.KeyBack, person(driver.KeyBack)); err != nil {
		t.Fatal(err)
	}
	if err := sendRemoteOrAPIKey(ta.api, stream, id, driver.KeyEnter, person(driver.KeyEnter)); err != nil {
		t.Fatal(err)
	}
	if err := sendRemoteOrAPIKey(ta.api, nil, id, driver.KeyHome, person(driver.KeyHome)); err != nil {
		t.Fatal(err)
	}
	if len(stream.keys) != 1 || stream.keys[0] != driver.KeyBack {
		t.Fatalf("stream keys %v", stream.keys)
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{"text", "handback", "takeover", "key", "key"}
	if len(got) != len(want) {
		t.Fatalf("requests %v", got)
	}
	for i, w := range want {
		if got[i]["action"] != w || got[i]["device"] != "iphone-13" || got[i]["auth"] != "Bearer tok-from-mac" {
			t.Errorf("request %d: %v", i, got[i])
		}
	}
	if got[0]["text"] != "hello" || got[3]["key"] != "enter" || got[4]["key"] != "home" {
		t.Errorf("requests %v", got)
	}
}

func TestRemotePhoneNeverFallsBackToLocalGateway(t *testing.T) {
	ta := newTestApp(t, fakeapi.OnePhone)
	id := remotepinky.EncodeID("iphone-13")
	if err := sendRemoteOrAPITouch(ta.api, nil, id, driver.TouchDown, screen.Point{}); !errors.Is(err, errRemoteNoStream) {
		t.Fatalf("touch without stream: %v", err)
	}
	if err := ta.personStop(id); !errors.Is(err, errRemoteStop) {
		t.Fatalf("stop: %v", err)
	}
	// Local phones still go to the gateway.
	if err := ta.personText("pixel-9", "x"); err != nil && strings.Contains(err.Error(), "unknown device") {
		t.Fatalf("local text: %v", err)
	}
}

func TestRemotePersonOldPinkySaysSo(t *testing.T) {
	ta := newTestApp(t, fakeapi.OnePhone)
	store := &secret.Memory{}
	ta.opt.Secrets = store
	_ = store.Save(secret.RemotePinkyTokenAccount, "tok")
	ts := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(ts.Close)
	ta.settings.RemotePinkyURL = ts.URL
	err := ta.personHandBack(remotepinky.EncodeID("iphone-13"))
	if !errors.Is(err, remotepinky.ErrPersonUnsupported) {
		t.Fatalf("old Pinky: %v", err)
	}
}
