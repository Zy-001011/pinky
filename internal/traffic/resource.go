package traffic

import (
	"net/url"
	"path"
	"strings"
)

// Resource types Pinky can infer from a decrypted request. "unknown"
// means the URL and headers were not enough; it is not a WebView-only
// class, and blocked or undecrypted requests stay unknown.
const (
	ResourceDocument   = "document"
	ResourceScript     = "script"
	ResourceStylesheet = "stylesheet"
	ResourceImage      = "image"
	ResourceFont       = "font"
	ResourceMedia      = "media"
	ResourceXHR        = "xhr"
	ResourceUnknown    = "unknown"
)

// ResourceType infers a coarse resource class from the request URL and
// headers. It never invents a WebView-specific channel.
func ResourceType(r Request) string {
	if r.Blocked || !r.Decrypted || r.URL == "" {
		return ResourceUnknown
	}
	ct := headerValue(r.ResponseHeaders, "Content-Type")
	if ct == "" {
		ct = headerValue(r.Headers, "Content-Type")
	}
	if typ := typeFromMIME(ct); typ != ResourceUnknown {
		return typ
	}
	if typ := typeFromPath(r.URL); typ != ResourceUnknown {
		return typ
	}
	accept := headerValue(r.Headers, "Accept")
	if typ := typeFromMIME(accept); typ != ResourceUnknown && typ != ResourceDocument {
		return typ
	}
	requested := headerValue(r.Headers, "X-Requested-With")
	dest := headerValue(r.Headers, "Sec-Fetch-Dest")
	mode := headerValue(r.Headers, "Sec-Fetch-Mode")
	switch strings.ToLower(dest) {
	case "document", "iframe", "frame":
		return ResourceDocument
	case "script":
		return ResourceScript
	case "style":
		return ResourceStylesheet
	case "image":
		return ResourceImage
	case "font":
		return ResourceFont
	case "audio", "video":
		return ResourceMedia
	case "empty", "xhr":
		return ResourceXHR
	}
	if strings.EqualFold(requested, "XMLHttpRequest") ||
		strings.EqualFold(mode, "cors") ||
		strings.Contains(strings.ToLower(accept), "application/json") {
		return ResourceXHR
	}
	if r.Method == "GET" && (accept == "" || strings.Contains(strings.ToLower(accept), "text/html")) {
		// A top-level navigation often looks like this; still only a guess.
		if dest == "" && mode != "cors" {
			return ResourceUnknown
		}
	}
	return ResourceUnknown
}

func headerValue(hs []Header, name string) string {
	for _, h := range hs {
		if strings.EqualFold(h.Name, name) {
			return h.Value
		}
	}
	return ""
}

func typeFromMIME(raw string) string {
	raw = strings.ToLower(raw)
	if i := strings.IndexByte(raw, ';'); i >= 0 {
		raw = raw[:i]
	}
	// Take the first offer in an Accept list.
	if i := strings.IndexByte(raw, ','); i >= 0 {
		raw = raw[:i]
	}
	raw = strings.TrimSpace(raw)
	switch {
	case raw == "" || raw == "*/*":
		return ResourceUnknown
	case strings.Contains(raw, "text/html") || raw == "application/xhtml+xml":
		return ResourceDocument
	case strings.Contains(raw, "javascript") || raw == "application/ecmascript":
		return ResourceScript
	case strings.Contains(raw, "text/css"):
		return ResourceStylesheet
	case strings.HasPrefix(raw, "image/"):
		return ResourceImage
	case strings.Contains(raw, "font/") || raw == "application/font-woff" || raw == "application/font-woff2" ||
		raw == "application/vnd.ms-fontobject":
		return ResourceFont
	case strings.HasPrefix(raw, "audio/") || strings.HasPrefix(raw, "video/"):
		return ResourceMedia
	case raw == "application/json" || strings.HasSuffix(raw, "+json") ||
		raw == "application/xml" || raw == "text/xml" || strings.HasSuffix(raw, "+xml"):
		return ResourceXHR
	}
	return ResourceUnknown
}

func typeFromPath(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ResourceUnknown
	}
	ext := strings.ToLower(path.Ext(u.Path))
	switch ext {
	case ".html", ".htm", ".xhtml":
		return ResourceDocument
	case ".js", ".mjs", ".cjs":
		return ResourceScript
	case ".css":
		return ResourceStylesheet
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".ico", ".bmp", ".avif":
		return ResourceImage
	case ".woff", ".woff2", ".ttf", ".otf", ".eot":
		return ResourceFont
	case ".mp4", ".webm", ".mp3", ".m4a", ".wav", ".ogg", ".mov":
		return ResourceMedia
	}
	return ResourceUnknown
}
