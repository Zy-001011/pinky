// Package remotepinky reaches a Pinky on another computer over the official
// MCP Streamable HTTP endpoint (Settings › Agents › Remote agents).
package remotepinky

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/gateway"
	"github.com/DIYgod/pinky/internal/mcp"
)

// IDPrefix starts the device id the client uses for a phone that lives on
// another Pinky, so it never collides with a phone of this computer.
const IDPrefix = "remote:"

// EncodeID is the id the window uses for a phone listed by another Pinky.
func EncodeID(id string) string { return IDPrefix + id }

// DecodeID reports whether id is a phone on another Pinky, and that phone's
// id on the other computer.
func DecodeID(id string) (string, bool) {
	if !strings.HasPrefix(id, IDPrefix) {
		return "", false
	}
	out := strings.TrimPrefix(id, IDPrefix)
	if out == "" {
		return "", false
	}
	return out, true
}

// IsRemote reports whether id is a phone on another Pinky.
func IsRemote(id string) bool {
	_, ok := DecodeID(id)
	return ok
}

// Phone is one phone listed by GET /phones on the other Pinky.
type Phone struct {
	ID         string               `json:"id"`
	Name       string               `json:"name"`
	Platform   driver.Platform      `json:"platform"`
	State      driver.State         `json:"state"`
	OSVersion  string               `json:"os_version,omitempty"`
	Status     gateway.DeviceStatus `json:"status"`
	StatusLine string               `json:"status_line,omitempty"`
	Logs       bool                 `json:"logs,omitempty"`
}

// View is the phone as the window lists it, with a remote id.
func (p Phone) View() gateway.DeviceView {
	st := p.Status
	if st == "" {
		if p.State == driver.StateOffline {
			st = gateway.DeviceOffline
		} else {
			st = gateway.DeviceIdle
		}
	}
	return gateway.DeviceView{
		Info: driver.Info{
			ID:        EncodeID(p.ID),
			Name:      p.Name,
			Platform:  p.Platform,
			State:     p.State,
			OSVersion: p.OSVersion,
		},
		Status:     st,
		StatusLine: p.StatusLine,
		Features:   gateway.Features{Logs: p.Logs},
	}
}

// Origin returns the other Pinky's origin (scheme, host, port) from the
// Remote agents URL the person pasted, which may end in /mcp.
func Origin(raw string) (string, error) {
	u, err := parseURL(raw)
	if err != nil {
		return "", err
	}
	return u.Scheme + "://" + u.Host, nil
}

// parseURL accepts the URL Settings shows, with or without /mcp.
func parseURL(raw string) (*url.URL, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, fmt.Errorf("remotepinky: no URL")
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("remotepinky: enter a URL like http://192.168.1.10:7465/mcp")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("remotepinky: the URL must start with http:// or https://")
	}
	return u, nil
}

// CheckURL says what is wrong with a Remote agents URL, or "" if it is fine.
func CheckURL(raw string) string {
	_, err := parseURL(raw)
	if err == nil {
		return ""
	}
	return err.Error()
}

// List asks the other Pinky for the phones it holds, at GET /phones, with
// the agent token as a bearer token.
func List(ctx context.Context, mcpURL, token string, client *http.Client) ([]Phone, error) {
	origin, err := Origin(mcpURL)
	if err != nil {
		return nil, err
	}
	if token == "" {
		return nil, fmt.Errorf("remotepinky: no agent token")
	}
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+mcp.PhonesPath, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode != http.StatusOK {
		msg := strings.TrimSpace(string(body))
		if msg == "" {
			msg = res.Status
		}
		return nil, fmt.Errorf("remotepinky: %s", msg)
	}
	var doc struct {
		Phones []Phone `json:"phones"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("remotepinky: reading the phone list: %w", err)
	}
	return doc.Phones, nil
}

// bearer adds the agent token to every request, as official MCP HTTP tests do.
type bearer struct {
	token string
	next  http.RoundTripper
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return b.next.RoundTrip(r)
}

// Connect opens an MCP Streamable HTTP session to the other Pinky, named
// so that computer shows it as "Pinky (remote)". The caller closes the
// session. Approvals stay on that Pinky.
func Connect(ctx context.Context, mcpURL, token, version string, client *http.Client) (*sdk.ClientSession, error) {
	origin, err := Origin(mcpURL)
	if err != nil {
		return nil, err
	}
	if token == "" {
		return nil, fmt.Errorf("remotepinky: no agent token")
	}
	if client == nil {
		client = http.DefaultClient
	}
	httpClient := *client
	rt := client.Transport
	if rt == nil {
		rt = http.DefaultTransport
	}
	httpClient.Transport = bearer{token, rt}
	tr := &sdk.StreamableClientTransport{Endpoint: origin + mcp.HTTPPath, MaxRetries: -1, HTTPClient: &httpClient}
	if version == "" {
		version = "1.0"
	}
	cl := sdk.NewClient(&sdk.Implementation{Name: mcp.BuiltinName, Version: version}, nil)
	return cl.Connect(ctx, tr, nil)
}
