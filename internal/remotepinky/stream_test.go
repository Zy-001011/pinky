package remotepinky

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"golang.org/x/net/websocket"

	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/gateway"
	"github.com/DIYgod/pinky/internal/mcp"
	"github.com/DIYgod/pinky/internal/screen"
	"github.com/DIYgod/pinky/internal/webmirror"
)

func TestDialStreamNeedsToken(t *testing.T) {
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "Pinky needs the agent token: send Authorization: Bearer <token>.", http.StatusUnauthorized)
	}))
	t.Cleanup(hs.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := DialStream(ctx, hs.URL+"/mcp", "", "p1"); err == nil {
		t.Fatal("dialed without a token")
	}
	if _, err := DialStream(ctx, hs.URL+"/mcp", "nope", "p1"); err == nil {
		t.Fatal("dialed with a refused token")
	}
}

func TestDialStreamGetsPacketsAndTouch(t *testing.T) {
	st := &dialStream{ch: make(chan driver.Packet, 8)}
	in := make(chan string, 8)
	src := dialSource{st: st, in: in}
	srv := webmirror.New(webmirror.Options{Source: src})
	const token = "agent-token"
	srv.SetAgentToken(token)
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "Pinky needs the agent token: send Authorization: Bearer <token>.", http.StatusUnauthorized)
			return
		}
		if r.URL.Path != mcp.MirrorWSPath {
			http.NotFound(w, r)
			return
		}
		srv.ServeWS(w, r)
	}))
	t.Cleanup(hs.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s, err := DialStream(ctx, hs.URL+"/mcp", token, "p1")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if !CanControl(s) {
		t.Fatal("the agent token should be allowed to tap")
	}
	if c := s.Codec(); c != driver.H264 {
		t.Fatalf("codec %q", c)
	}
	if w, h := s.Size(); w != 640 || h != 360 {
		t.Fatalf("size %dx%d", w, h)
	}
	want := driver.Packet{Data: []byte{0, 0, 0, 1, 0x65, 0x01}, KeyFrame: true, PTS: 2 * time.Millisecond}
	st.ch <- want
	select {
	case got := <-s.Packets():
		if !got.KeyFrame || string(got.Data) != string(want.Data) || got.PTS != want.PTS {
			t.Fatalf("packet %+v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no packet")
	}
	if err := s.(*packetStream).Touch(driver.TouchDown, screen.Point{X: 320, Y: 180}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-in:
	case <-time.After(3 * time.Second):
		t.Fatal("touch was not forwarded")
	}
}

type dialStream struct {
	ch chan driver.Packet
}

func (f *dialStream) Codec() driver.Codec           { return driver.H264 }
func (f *dialStream) Size() (int, int)              { return 640, 360 }
func (f *dialStream) Packets() <-chan driver.Packet { return f.ch }
func (f *dialStream) Err() error                    { return nil }
func (f *dialStream) Close() error                  { return nil }

type dialSource struct {
	st *dialStream
	in chan string
}

func (s dialSource) Devices() []gateway.DeviceView {
	return []gateway.DeviceView{
		{Info: driver.Info{ID: "p1", Name: "iPhone", Platform: driver.IOS, State: driver.StateOnline}},
	}
}

func (s dialSource) Stream(context.Context, string, driver.StreamOptions) (driver.Stream, error) {
	return s.st, nil
}

func (s dialSource) Touch(_ string, a driver.TouchAction, p screen.Point) error {
	select {
	case s.in <- string(a):
	default:
	}
	_ = p
	return nil
}

func (s dialSource) Key(string, driver.Key) error { return nil }

var _ webmirror.Source = dialSource{}

func TestDialStreamPingsToKeepTheMirrorAlive(t *testing.T) {
	old := pingEvery
	pingEvery = 40 * time.Millisecond
	t.Cleanup(func() { pingEvery = old })

	pings := make(chan struct{}, 8)
	hs := httptest.NewServer(websocket.Server{
		Handshake: func(cfg *websocket.Config, r *http.Request) error {
			if r.Header.Get("Authorization") != "Bearer agent-token" {
				return http.ErrAbortHandler
			}
			return nil
		},
		Handler: func(ws *websocket.Conn) {
			defer ws.Close()
			var h hello
			if err := websocket.JSON.Receive(ws, &h); err != nil {
				return
			}
			_ = websocket.JSON.Send(ws, serverMsg{Type: "devices", Device: h.Device, Control: true})
			_ = websocket.JSON.Send(ws, serverMsg{Type: "config", Codec: "h264", Width: 640, Height: 360})
			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) {
				_ = ws.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
				var raw []byte
				if err := websocket.Message.Receive(ws, &raw); err != nil {
					return
				}
				var m clientMsg
				if json.Unmarshal(raw, &m) != nil {
					continue
				}
				if m.Type == "ping" {
					select {
					case pings <- struct{}{}:
					default:
					}
				}
			}
		},
	})
	t.Cleanup(hs.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	s, err := DialStream(ctx, hs.URL+"/mcp", "agent-token", "p1")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	got := 0
	wait := time.After(1500 * time.Millisecond)
	for got < 2 {
		select {
		case <-pings:
			got++
		case <-wait:
			t.Fatalf("got %d pings, want at least 2; the Mac /mirror/ws server would close this socket after 90s of silence", got)
		}
	}
}
