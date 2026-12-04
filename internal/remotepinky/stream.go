package remotepinky

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/websocket"

	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/mcp"
	"github.com/DIYgod/pinky/internal/screen"
	"github.com/DIYgod/pinky/internal/webmirror"
)

// hello is the first WebSocket message, as official webmirror.hello.
type hello struct {
	Token  string `json:"token"`
	Device string `json:"device"`
	Format string `json:"format,omitempty"`
}

type serverMsg struct {
	Type    string `json:"type"`
	Device  string `json:"device,omitempty"`
	Control bool   `json:"control,omitempty"`
	Codec   string `json:"codec,omitempty"`
	Width   int    `json:"width,omitempty"`
	Height  int    `json:"height,omitempty"`
	Error   string `json:"error,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

type clientMsg struct {
	Type string  `json:"type"`
	A    string  `json:"a,omitempty"`
	X    float64 `json:"x,omitempty"`
	Y    float64 `json:"y,omitempty"`
	Turn int     `json:"turn,omitempty"`
	Key  string  `json:"key,omitempty"`
}

// packetStream is one remote phone's live screen, over /mirror/ws.
type packetStream struct {
	ws      *websocket.Conn
	device  string
	control bool

	mu    sync.Mutex
	codec driver.Codec
	w, h  int
	turn  int
	err   error
	ch    chan driver.Packet
	done  chan struct{}
}

// DialStream opens the official web-mirror WebSocket on the other Pinky's
// Remote agents server, at /mirror/ws, with the agent token. The caller
// closes the stream. Touches and keys go on the same connection when the
// other Pinky grants control (it does for the agent token).
func DialStream(ctx context.Context, mcpURL, token, deviceID string) (driver.Stream, error) {
	origin, err := Origin(mcpURL)
	if err != nil {
		return nil, err
	}
	if token == "" {
		return nil, fmt.Errorf("remotepinky: no agent token")
	}
	if deviceID == "" {
		return nil, fmt.Errorf("remotepinky: no device")
	}
	wsURL := "ws" + strings.TrimPrefix(origin, "http") + mcp.MirrorWSPath
	cfg, err := websocket.NewConfig(wsURL, origin)
	if err != nil {
		return nil, err
	}
	cfg.Header.Set("Authorization", "Bearer "+token)
	// DialConfig does not take a context; bound the handshake ourselves.
	type result struct {
		ws  *websocket.Conn
		err error
	}
	ch := make(chan result, 1)
	go func() {
		ws, err := websocket.DialConfig(cfg)
		ch <- result{ws, err}
	}()
	var ws *websocket.Conn
	select {
	case <-ctx.Done():
		go func() {
			if r := <-ch; r.ws != nil {
				r.ws.Close()
			}
		}()
		return nil, ctx.Err()
	case r := <-ch:
		if r.err != nil {
			return nil, fmt.Errorf("remotepinky: mirror: %w", r.err)
		}
		ws = r.ws
	}
	if err := websocket.JSON.Send(ws, hello{Token: token, Device: deviceID, Format: webmirror.FormatPackets}); err != nil {
		ws.Close()
		return nil, fmt.Errorf("remotepinky: hello: %w", err)
	}

	s := &packetStream{
		ws:     ws,
		device: deviceID,
		codec:  driver.H264,
		ch:     make(chan driver.Packet, 8),
		done:   make(chan struct{}),
	}
	if err := s.readHello(ctx); err != nil {
		ws.Close()
		return nil, err
	}
	go s.readLoop()
	go s.pingLoop()
	return s, nil
}

// pingEvery is how often this client pings /mirror/ws, matching the official
// web page (internal/webmirror/page.html). The server closes a socket it
// has not heard from for 90s (webmirror idleTimeout). Without these pings,
// a Windows Pinky watching a Mac phone is cut off every 90 seconds and the
// picture looks like a frequent disconnect.
var pingEvery = 20 * time.Second

func (s *packetStream) pingLoop() {
	t := time.NewTicker(pingEvery)
	defer t.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-t.C:
			if err := s.send(clientMsg{Type: "ping"}); err != nil {
				return
			}
		}
	}
}

func (s *packetStream) readHello(ctx context.Context) error {
	// devices, then a config (pumpPackets sends one), or an error.
	deadline := time.Now().Add(10 * time.Second)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	s.ws.SetReadDeadline(deadline)
	gotDevices := false
	for i := 0; i < 6; i++ {
		var raw []byte
		if err := websocket.Message.Receive(s.ws, &raw); err != nil {
			return fmt.Errorf("remotepinky: mirror hello: %w", err)
		}
		var m serverMsg
		if err := json.Unmarshal(raw, &m); err != nil {
			return fmt.Errorf("remotepinky: mirror hello: %w", err)
		}
		switch m.Type {
		case "error":
			detail := m.Error
			if m.Detail != "" {
				detail = m.Detail
			}
			return fmt.Errorf("remotepinky: mirror: %s", detail)
		case "devices":
			s.control = m.Control
			if m.Device == "" {
				return fmt.Errorf("remotepinky: that Pinky lists no phone to show")
			}
			gotDevices = true
		case "config":
			s.applyConfig(m)
			return nil
		}
		if gotDevices && m.Type != "devices" && m.Type != "config" {
			return nil
		}
	}
	if !gotDevices {
		return fmt.Errorf("remotepinky: mirror: no phone list")
	}
	return nil
}

func (s *packetStream) applyConfig(m serverMsg) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m.Codec != "" {
		s.codec = driver.Codec(m.Codec)
		if strings.HasPrefix(m.Codec, "hvc") || strings.HasPrefix(m.Codec, "hev") {
			s.codec = driver.HEVC
		} else if strings.HasPrefix(m.Codec, "avc") || strings.HasPrefix(m.Codec, "h264") {
			s.codec = driver.H264
		}
	}
	if m.Width > 0 && m.Height > 0 {
		s.w, s.h = m.Width, m.Height
	}
}

func (s *packetStream) readLoop() {
	defer close(s.ch)
	defer close(s.done)
	for {
		s.ws.SetReadDeadline(time.Now().Add(90 * time.Second))
		var raw []byte
		if err := websocket.Message.Receive(s.ws, &raw); err != nil {
			s.mu.Lock()
			if s.err == nil && err != io.EOF {
				s.err = err
			}
			s.mu.Unlock()
			return
		}
		if len(raw) > 0 && raw[0] == '{' {
			var m serverMsg
			if json.Unmarshal(raw, &m) != nil {
				continue
			}
			switch m.Type {
			case "config":
				s.applyConfig(m)
			case "ended", "error":
				s.mu.Lock()
				if m.Detail != "" {
					s.err = fmt.Errorf("remotepinky: mirror: %s", m.Detail)
				} else if m.Error != "" {
					s.err = fmt.Errorf("remotepinky: mirror: %s", m.Error)
				}
				s.mu.Unlock()
				return
			}
			continue
		}
		p, err := webmirror.ParsePacket(raw)
		if err != nil {
			continue
		}
		s.mu.Lock()
		s.turn = p.Turn
		s.mu.Unlock()
		select {
		case s.ch <- p:
		default:
			// A slow consumer keeps the newest pictures only: drop this one.
		}
	}
}

func (s *packetStream) Codec() driver.Codec {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.codec
}

func (s *packetStream) Size() (int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w, s.h
}

func (s *packetStream) Packets() <-chan driver.Packet { return s.ch }

func (s *packetStream) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

func (s *packetStream) Close() error {
	s.mu.Lock()
	if s.err == nil {
		s.err = io.EOF
	}
	s.mu.Unlock()
	return s.ws.Close()
}

// Touch implements the input the window mirror sends, in upright picture
// pixels, over the same WebSocket.
func (s *packetStream) Touch(a driver.TouchAction, p screen.Point) error {
	s.mu.Lock()
	w, h, turn, ok := s.w, s.h, s.turn, s.control
	s.mu.Unlock()
	if !ok {
		return fmt.Errorf("remotepinky: taps stay on the other computer")
	}
	uw, uh := w, h
	if turn%2 == 1 {
		uw, uh = h, w
	}
	var x, y float64
	if uw > 0 && uh > 0 {
		x = float64(p.X) / float64(uw)
		y = float64(p.Y) / float64(uh)
	}
	return s.send(clientMsg{Type: "touch", A: string(a), X: x, Y: y, Turn: turn})
}

// Key sends Back or Home on the same WebSocket.
func (s *packetStream) Key(k driver.Key) error {
	s.mu.Lock()
	ok := s.control
	s.mu.Unlock()
	if !ok {
		return fmt.Errorf("remotepinky: keys stay on the other computer")
	}
	return s.send(clientMsg{Type: "key", Key: string(k)})
}

func (s *packetStream) send(m clientMsg) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return websocket.JSON.Send(s.ws, m)
}

// CanControl reports whether the other Pinky granted input on this stream.
func CanControl(s driver.Stream) bool {
	ps, ok := s.(*packetStream)
	if !ok {
		return false
	}
	ps.mu.Lock()
	defer ps.mu.Unlock()
	return ps.control
}
