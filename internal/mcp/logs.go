package mcp

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/DIYgod/pinky/internal/driver"
)

// LogsPath is one app's log on the Streamable HTTP server, next to
// /mcp, /phones and /mirror/ws. Another Pinky can read an iPhone (or
// Android) app log this computer already follows. Every request needs
// the agent token. This is not a new port.
const LogsPath = "/logs"

// CapturePath starts or stops the person's file-backed follow on this
// computer, so another Pinky can keep collecting without a running task.
const CapturePath = "/logs/capture"

// FilePath is today's log file for one app and source, so another
// Pinky can open a local copy. Every request needs the agent token.
const FilePath = "/logs/file"

// AppsPath lists one phone's apps and the app in front, for the log
// pane on another Pinky.
const AppsPath = "/apps"

func (h *HTTP) serveLogs(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("device"))
	if id == "" {
		http.Error(w, "Pinky needs a device query (?device=).", http.StatusBadRequest)
		return
	}
	switch r.Method {
	case http.MethodGet:
		appID := strings.TrimSpace(r.URL.Query().Get("app"))
		src := driver.LogSource(strings.TrimSpace(r.URL.Query().Get("source"))).Normalize()
		if appID == "" {
			fg, err := h.s.g.ForegroundApp(r.Context(), id)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			appID = fg.App.ID
		}
		if appID == "" {
			http.Error(w, "Pinky needs an app query (?app=), or an app in front.", http.StatusBadRequest)
			return
		}
		q := driver.LogQuery{App: driver.App{ID: appID}, Max: 5000, Source: src}
		view, err := h.s.g.PersonAppLogs(r.Context(), id, q)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(logViewReply{
			LogResult:         view.LogResult,
			FrontendAvailable: view.Frontend.Available,
			FrontendReason:    view.Frontend.Reason,
		})
	case http.MethodDelete:
		// The person's follow does not call StopAppLogs: that would
		// also stop an agent's phone_logs follower on this phone.
		h.s.g.StopRuntimeLogs(id)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.Header().Set("Allow", "GET, DELETE")
		http.Error(w, "Pinky reads logs with GET and stops a follow with DELETE.", http.StatusMethodNotAllowed)
	}
}

type appInfo struct {
	ID     string `json:"id"`
	Name   string `json:"name,omitempty"`
	System bool   `json:"system,omitempty"`
}

type appsReply struct {
	Apps    []appInfo `json:"apps"`
	Current *appInfo  `json:"current,omitempty"`
	PID     int       `json:"pid,omitempty"`
}

func (h *HTTP) serveApps(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "Pinky lists apps with GET.", http.StatusMethodNotAllowed)
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("device"))
	if id == "" {
		http.Error(w, "Pinky needs a device query (?device=).", http.StatusBadRequest)
		return
	}
	apps, err := h.s.g.DeviceApps(r.Context(), id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	out := appsReply{Apps: []appInfo{}}
	for _, a := range apps {
		out.Apps = append(out.Apps, appInfo{ID: a.ID, Name: a.Name, System: a.System})
	}
	if fg, err := h.s.g.ForegroundApp(r.Context(), id); err == nil && fg.App.ID != "" {
		cur := appInfo{ID: fg.App.ID, Name: fg.App.Name, System: fg.App.System}
		out.Current = &cur
		out.PID = fg.PID
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

type logViewReply struct {
	driver.LogResult
	FrontendAvailable bool   `json:"frontend_available,omitempty"`
	FrontendReason    string `json:"frontend_reason,omitempty"`
}

func (h *HTTP) serveLogCapture(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("device"))
	if id == "" {
		http.Error(w, "Pinky needs a device query (?device=).", http.StatusBadRequest)
		return
	}
	switch r.Method {
	case http.MethodPost:
		appID := strings.TrimSpace(r.URL.Query().Get("app"))
		follow := r.URL.Query().Get("follow") == "1" || strings.EqualFold(r.URL.Query().Get("follow"), "true")
		if appID == "" && !follow {
			fg, err := h.s.g.ForegroundApp(r.Context(), id)
			if err == nil {
				appID = fg.App.ID
			}
		}
		if err := h.s.g.StartAppLogCapture(r.Context(), id, driver.App{ID: appID}, follow); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case http.MethodDelete:
		h.s.g.StopAppLogCapture(id)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.Header().Set("Allow", "POST, DELETE")
		http.Error(w, "Pinky starts a capture with POST and stops it with DELETE.", http.StatusMethodNotAllowed)
	}
}

func (h *HTTP) serveLogFile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "Pinky reads a log file with GET.", http.StatusMethodNotAllowed)
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("device"))
	if id == "" {
		http.Error(w, "Pinky needs a device query (?device=).", http.StatusBadRequest)
		return
	}
	appID := strings.TrimSpace(r.URL.Query().Get("app"))
	src := driver.LogSource(strings.TrimSpace(r.URL.Query().Get("source"))).Normalize()
	if appID == "" {
		fg, err := h.s.g.ForegroundApp(r.Context(), id)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		appID = fg.App.ID
	}
	if appID == "" {
		http.Error(w, "Pinky needs an app query (?app=), or an app in front.", http.StatusBadRequest)
		return
	}
	data, path, err := h.s.g.ReadAppLogFile(r.Context(), id, driver.App{ID: appID}, src)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	name := path[strings.LastIndexAny(path, `/\`)+1:]
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if name != "" {
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	}
	if len(data) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Write(data)
}
