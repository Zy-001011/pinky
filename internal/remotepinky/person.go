package remotepinky

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/mcp"
)

// Person actions POST /person takes on the other Pinky.
const (
	PersonText     = "text"
	PersonKey      = "key"
	PersonHandBack = "handback"
	PersonTakeOver = "takeover"
)

// ErrPersonUnsupported is returned when the other Pinky has no POST
// /person, because it is older than this one.
var ErrPersonUnsupported = errors.New("the Pinky on the other computer is too old for this: update Pinky there to type, press keys, hand the phone back or take it over from here")

// Person asks the other Pinky to do what the person did on a phone it
// holds, at POST /person, with the agent token as a bearer token. deviceID
// is the phone's id on that computer, not the remote: prefixed id.
func Person(ctx context.Context, mcpURL, token, deviceID, action, text string, key driver.Key, client *http.Client) error {
	origin, err := Origin(mcpURL)
	if err != nil {
		return err
	}
	if token == "" {
		return fmt.Errorf("remotepinky: no agent token")
	}
	if deviceID == "" {
		return fmt.Errorf("remotepinky: no device")
	}
	if client == nil {
		client = http.DefaultClient
	}
	body, err := json.Marshal(map[string]string{
		"device": deviceID,
		"action": action,
		"text":   text,
		"key":    string(key),
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+mcp.PersonPath, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	reply, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	switch {
	case res.StatusCode == http.StatusNoContent || res.StatusCode == http.StatusOK:
		return nil
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusMethodNotAllowed:
		return ErrPersonUnsupported
	case res.StatusCode == http.StatusUnauthorized:
		return fmt.Errorf("remotepinky: the other Pinky did not accept the agent token; pair again in Settings › Agents")
	}
	msg := strings.TrimSpace(string(reply))
	if msg == "" {
		msg = res.Status
	}
	return fmt.Errorf("the other Pinky: %s", msg)
}
