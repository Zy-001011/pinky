package remotepinky

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/gateway"
	"github.com/DIYgod/pinky/internal/mcp"
)

// LogQuery is what the log pane asks of another Pinky: one app, native
// or frontend lines of that app.
type LogQuery struct {
	App    string
	Source driver.LogSource
}

// Logs reads the other Pinky's log for one app on a phone it holds, at
// GET /logs?device=&app=&source=, with the agent token as a bearer token.
// The phone id is the one on that computer, not the remote: prefixed id.
func Logs(ctx context.Context, mcpURL, token, deviceID string, q LogQuery, client *http.Client) (driver.LogResult, error) {
	origin, err := Origin(mcpURL)
	if err != nil {
		return driver.LogResult{}, err
	}
	if token == "" {
		return driver.LogResult{}, fmt.Errorf("remotepinky: no agent token")
	}
	if deviceID == "" {
		return driver.LogResult{}, fmt.Errorf("remotepinky: no device")
	}
	if client == nil {
		client = http.DefaultClient
	}
	u, err := url.Parse(origin + mcp.LogsPath)
	if err != nil {
		return driver.LogResult{}, err
	}
	vals := url.Values{"device": {deviceID}}
	if q.App != "" {
		vals.Set("app", q.App)
	}
	if q.Source.Normalize() == driver.LogSourceFrontend {
		vals.Set("source", string(driver.LogSourceFrontend))
	}
	u.RawQuery = vals.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return driver.LogResult{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := client.Do(req)
	if err != nil {
		return driver.LogResult{}, err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if res.StatusCode != http.StatusOK {
		msg := string(body)
		if msg == "" {
			msg = res.Status
		}
		return driver.LogResult{}, fmt.Errorf("remotepinky: %s", msg)
	}
	var out driver.LogResult
	if err := json.Unmarshal(body, &out); err != nil {
		return driver.LogResult{}, fmt.Errorf("remotepinky: reading the log: %w", err)
	}
	return out, nil
}

// StopLogs ends the other Pinky's runtime log follow for that phone,
// at DELETE /logs?device=.
func StopLogs(ctx context.Context, mcpURL, token, deviceID string, client *http.Client) error {
	origin, err := Origin(mcpURL)
	if err != nil {
		return err
	}
	if token == "" {
		return fmt.Errorf("remotepinky: no agent token")
	}
	if client == nil {
		client = http.DefaultClient
	}
	u := origin + mcp.LogsPath + "?device=" + url.QueryEscape(deviceID)
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
	if res.StatusCode != http.StatusNoContent && res.StatusCode != http.StatusOK {
		return fmt.Errorf("remotepinky: %s", res.Status)
	}
	return nil
}

// AppsResult is GET /apps?device= on the other Pinky.
type AppsResult struct {
	Apps    []gateway.InstalledApp
	Current gateway.InstalledApp
	PID     int
}

// Apps lists the other Pinky's apps on a phone it holds, and the app
// in front when that computer can name it.
func Apps(ctx context.Context, mcpURL, token, deviceID string, client *http.Client) (AppsResult, error) {
	origin, err := Origin(mcpURL)
	if err != nil {
		return AppsResult{}, err
	}
	if token == "" {
		return AppsResult{}, fmt.Errorf("remotepinky: no agent token")
	}
	if deviceID == "" {
		return AppsResult{}, fmt.Errorf("remotepinky: no device")
	}
	if client == nil {
		client = http.DefaultClient
	}
	u := origin + mcp.AppsPath + "?device=" + url.QueryEscape(deviceID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return AppsResult{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := client.Do(req)
	if err != nil {
		return AppsResult{}, err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode != http.StatusOK {
		msg := string(body)
		if msg == "" {
			msg = res.Status
		}
		return AppsResult{}, fmt.Errorf("remotepinky: %s", msg)
	}
	var doc struct {
		Apps    []struct{ ID, Name string; System bool } `json:"apps"`
		Current *struct{ ID, Name string; System bool }  `json:"current"`
		PID     int                                      `json:"pid"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return AppsResult{}, fmt.Errorf("remotepinky: reading the apps: %w", err)
	}
	out := AppsResult{PID: doc.PID}
	for _, a := range doc.Apps {
		out.Apps = append(out.Apps, gateway.InstalledApp{ID: a.ID, Name: a.Name, System: a.System})
	}
	if doc.Current != nil {
		out.Current = gateway.InstalledApp{ID: doc.Current.ID, Name: doc.Current.Name, System: doc.Current.System}
	}
	return out, nil
}
