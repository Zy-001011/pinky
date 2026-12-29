package mcp

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/gateway"
)

// PersonPath is where another Pinky's window sends what the person does
// on a phone this computer holds and the live-screen WebSocket does not
// carry: typed or pasted text, keys other than Back and Home, Hand back
// and Take over. It calls the same gateway methods the window on this
// computer calls, as the person, and starts no agent task or lease.
// Every request needs the agent token, as /phones does.
const PersonPath = "/person"

// maxPersonBody bounds a POST /person body: typed text, with room for a
// long paste.
const maxPersonBody = 1 << 20

// personRequest is the POST /person body.
type personRequest struct {
	Device string `json:"device"`
	Action string `json:"action"` // "text", "key", "handback" or "takeover"
	Text   string `json:"text,omitempty"`
	Key    string `json:"key,omitempty"`
	Note   string `json:"note,omitempty"` // Hand back: the note for a waiting phone_handoff
}

// personKeys are the keys POST /person accepts, the keys the window on
// this computer can send.
var personKeys = map[driver.Key]bool{
	driver.KeyBack: true, driver.KeyHome: true, driver.KeyRecents: true,
	driver.KeyEnter: true, driver.KeyTab: true, driver.KeyDelete: true,
	driver.KeyForwardDelete: true, driver.KeyEscape: true,
	driver.KeyDpadUp: true, driver.KeyDpadDown: true, driver.KeyDpadLeft: true, driver.KeyDpadRight: true,
	driver.KeyPageUp: true, driver.KeyPageDown: true,
}

func (h *HTTP) servePerson(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "Pinky takes the person's input with POST.", http.StatusMethodNotAllowed)
		return
	}
	var req personRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxPersonBody))
	if err := dec.Decode(&req); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			http.Error(w, "Pinky takes at most 1 MB of input at once.", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "Pinky could not read the input: "+err.Error(), http.StatusBadRequest)
		return
	}
	id := strings.TrimSpace(req.Device)
	if id == "" {
		http.Error(w, "Pinky needs a device.", http.StatusBadRequest)
		return
	}
	var err error
	switch req.Action {
	case "text":
		if req.Text == "" {
			http.Error(w, "Pinky needs text to type.", http.StatusBadRequest)
			return
		}
		err = h.s.g.Text(id, req.Text)
	case "key":
		k := driver.Key(req.Key)
		if !personKeys[k] {
			http.Error(w, "Pinky does not know the key "+req.Key+".", http.StatusBadRequest)
			return
		}
		err = h.s.g.Key(id, k)
	case "handback":
		err = h.s.g.HandBack(id, req.Note)
	case "takeover":
		err = h.s.g.TakeOver(id)
	default:
		http.Error(w, "Pinky does not know the action "+req.Action+": use text, key, handback or takeover.", http.StatusBadRequest)
		return
	}
	if err != nil {
		// Not 404: the other Pinky reads 404 as "this Pinky is too old".
		status := http.StatusBadRequest
		if errors.Is(err, gateway.ErrUnknownDevice) {
			status = http.StatusUnprocessableEntity
		}
		http.Error(w, err.Error(), status)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
