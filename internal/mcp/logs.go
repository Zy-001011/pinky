package mcp

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/DIYgod/pinky/internal/driver"
)

// LogsPath is the phone's runtime log on the Streamable HTTP server,
// next to /mcp, /phones and /mirror/ws. Another Pinky can read the
// iPhone (or Android) log this computer already follows. Every request
// needs the agent token. This is not a new port.
const LogsPath = "/logs"

func (h *HTTP) serveLogs(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("device"))
	if id == "" {
		http.Error(w, "Pinky needs a device query (?device=).", http.StatusBadRequest)
		return
	}
	switch r.Method {
	case http.MethodGet:
		q := driver.LogQuery{Max: 2000}
		res, err := h.s.g.RuntimeLogs(r.Context(), id, q)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(res)
	case http.MethodDelete:
		h.s.g.StopRuntimeLogs(id)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.Header().Set("Allow", "GET, DELETE")
		http.Error(w, "Pinky reads logs with GET and stops a follow with DELETE.", http.StatusMethodNotAllowed)
	}
}
