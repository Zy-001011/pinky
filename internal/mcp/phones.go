package mcp

import (
	"encoding/json"
	"net/http"

	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/gateway"
)

// PhonesPath is the URL of the phone list on the Streamable HTTP server,
// next to /mcp. Another Pinky (or a script) can list the phones this
// computer holds without starting a task. Every request needs the agent
// token, as /mcp does.
const PhonesPath = "/phones"

// phoneInfo is one phone in the GET /phones reply.
type phoneInfo struct {
	ID         string               `json:"id"`
	Name       string               `json:"name"`
	Platform   driver.Platform      `json:"platform"`
	State      driver.State         `json:"state"`
	OSVersion  string               `json:"os_version,omitempty"`
	Status     gateway.DeviceStatus `json:"status"`
	StatusLine string               `json:"status_line,omitempty"`
	Logs       bool                 `json:"logs,omitempty"`
}

func (h *HTTP) servePhones(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "Pinky lists phones with GET.", http.StatusMethodNotAllowed)
		return
	}
	var phones []phoneInfo
	for _, d := range h.s.g.Devices() {
		phones = append(phones, phoneInfo{
			ID:         d.Info.ID,
			Name:       d.Info.Name,
			Platform:   d.Info.Platform,
			State:      d.Info.State,
			OSVersion:  d.Info.OSVersion,
			Status:     d.Status,
			StatusLine: d.StatusLine,
			Logs:       d.Features.Logs,
		})
	}
	if phones == nil {
		phones = []phoneInfo{}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"phones": phones})
}
