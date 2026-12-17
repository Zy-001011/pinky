package cdpconsole

import (
	"bufio"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// Target is one inspectable page from GET /json.
type Target struct {
	ID                   string `json:"id"`
	Type                 string `json:"type"`
	Title                string `json:"title"`
	URL                  string `json:"url"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}

// ListTargets reads Chrome DevTools' GET /json (or /json/list) on conn.
func ListTargets(conn net.Conn, host string) ([]Target, error) {
	if host == "" {
		host = "localhost"
	}
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return nil, err
	}
	if _, err := io.WriteString(conn, "GET /json/list HTTP/1.1\r\nHost: "+host+"\r\nConnection: close\r\n\r\n"); err != nil {
		return nil, err
	}
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("cdp: GET /json/list: %s", res.Status)
	}
	var out []Target
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("cdp: reading targets: %w", err)
	}
	return out, nil
}

// SocketPath is the path of a target's debugger websocket URL.
func SocketPath(t Target) string {
	u := t.WebSocketDebuggerURL
	if u == "" && t.ID != "" {
		return "/devtools/page/" + t.ID
	}
	if i := strings.Index(u, "://"); i >= 0 {
		u = u[i+3:]
		if j := strings.IndexByte(u, '/'); j >= 0 {
			return u[j:]
		}
	}
	if strings.HasPrefix(u, "/") {
		return u
	}
	return "/devtools/page/" + t.ID
}

// UpgradeWebSocket performs a client WebSocket handshake on a fresh
// connection already opened to the DevTools socket.
func UpgradeWebSocket(conn net.Conn, path, host string) error {
	if host == "" {
		host = "localhost"
	}
	if path == "" {
		path = "/"
	}
	key := make([]byte, 16)
	if _, err := rand.Read(key); err != nil {
		return err
	}
	sec := base64.StdEncoding.EncodeToString(key)
	req := "GET " + path + " HTTP/1.1\r\n" +
		"Host: " + host + "\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Key: " + sec + "\r\n" +
		"Sec-WebSocket-Version: 13\r\n\r\n"
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}
	if _, err := io.WriteString(conn, req); err != nil {
		return err
	}
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusSwitchingProtocols {
		return fmt.Errorf("cdp: websocket handshake: %s", res.Status)
	}
	_ = conn.SetDeadline(time.Time{})
	want := wsAccept(sec)
	if got := res.Header.Get("Sec-WebSocket-Accept"); got != "" && got != want {
		return fmt.Errorf("cdp: bad websocket accept")
	}
	return nil
}

func wsAccept(sec string) string {
	h := sha1.New()
	io.WriteString(h, sec)
	io.WriteString(h, "258EAFA5-E914-47DA-95CA-C5AB0DC85B11")
	return base64.StdEncoding.EncodeToString(h.Sum(nil))
}

// WriteText writes a masked WebSocket text frame (clients must mask).
func WriteText(conn net.Conn, payload []byte) error {
	mask := make([]byte, 4)
	if _, err := rand.Read(mask); err != nil {
		return err
	}
	n := len(payload)
	var hdr []byte
	switch {
	case n < 126:
		hdr = []byte{0x81, 0x80 | byte(n)}
	case n <= 0xffff:
		hdr = []byte{0x81, 0x80 | 126, byte(n >> 8), byte(n)}
	default:
		hdr = []byte{0x81, 0x80 | 127,
			0, 0, 0, 0,
			byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}
	}
	hdr = append(hdr, mask...)
	data := make([]byte, n)
	for i := range payload {
		data[i] = payload[i] ^ mask[i%4]
	}
	_, err := conn.Write(append(hdr, data...))
	return err
}

// ReadText reads one WebSocket text or close frame. Close returns io.EOF.
func ReadText(conn net.Conn) ([]byte, error) {
	var h [2]byte
	if _, err := io.ReadFull(conn, h[:]); err != nil {
		return nil, err
	}
	op := h[0] & 0x0f
	masked := h[1]&0x80 != 0
	n := int(h[1] & 0x7f)
	switch n {
	case 126:
		var ext [2]byte
		if _, err := io.ReadFull(conn, ext[:]); err != nil {
			return nil, err
		}
		n = int(ext[0])<<8 | int(ext[1])
	case 127:
		var ext [8]byte
		if _, err := io.ReadFull(conn, ext[:]); err != nil {
			return nil, err
		}
		n = int(ext[4])<<24 | int(ext[5])<<16 | int(ext[6])<<8 | int(ext[7])
	}
	var mask [4]byte
	if masked {
		if _, err := io.ReadFull(conn, mask[:]); err != nil {
			return nil, err
		}
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(conn, payload); err != nil {
		return nil, err
	}
	if masked {
		for i := range payload {
			payload[i] ^= mask[i%4]
		}
	}
	if op == 0x8 {
		return nil, io.EOF
	}
	if op == 0x9 { // ping: ignore payload, caller may write pong
		return ReadText(conn)
	}
	if op != 0x1 && op != 0x0 {
		return nil, fmt.Errorf("cdp: websocket opcode %d", op)
	}
	return payload, nil
}

// WriteJSON sends a CDP command.
func WriteJSON(conn net.Conn, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return WriteText(conn, b)
}

// ReadEvent reads one JSON object from the websocket.
func ReadEvent(conn net.Conn) (map[string]any, error) {
	b, err := ReadText(conn)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	return m, nil
}
