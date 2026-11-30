package remotepinky

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/mcp"
)

// Logs reads the other Pinky's runtime log for a phone it holds, at
// GET /logs?device=, with the agent token as a bearer token. The phone
// id is the one on that computer, not the remote: prefixed id.
func Logs(ctx context.Context, mcpURL, token, deviceID string, client *http.Client) (driver.LogResult, error) {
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
	u := origin + mcp.LogsPath + "?device=" + url.QueryEscape(deviceID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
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
