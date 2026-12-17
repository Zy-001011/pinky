package ui

import (
	"context"
	"fmt"

	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/gateway"
	"github.com/DIYgod/pinky/internal/remotepinky"
	"github.com/DIYgod/pinky/internal/screen"
	"github.com/DIYgod/pinky/internal/secret"
)

// remoteInput is input forwarded over a stream opened with DialStream.
type remoteInput interface {
	Touch(a driver.TouchAction, p screen.Point) error
	Key(k driver.Key) error
}

func (a *app) dialRemoteStream(ctx context.Context, mcpURL, deviceID string) (driver.Stream, error) {
	store := a.secrets()
	if !secret.Supported(store) {
		return nil, fmt.Errorf("this computer can't read the agent token from a keychain")
	}
	token, err := secret.Get(ctx, store, secret.RemotePinkyTokenAccount)
	if err != nil {
		return nil, err
	}
	return remotepinky.DialStream(ctx, mcpURL, token, deviceID)
}

// inputOf is the remote input attached to a phone's mirror, or nil. Call it
// on the main thread and pass the result into a.call.
func (a *app) inputOf(id string) remoteInput {
	if m := a.mirrors[id]; m != nil {
		return m.remote
	}
	return nil
}

func sendRemoteOrAPITouch(api gateway.API, in remoteInput, id string, act driver.TouchAction, pt screen.Point) error {
	if in != nil {
		return in.Touch(act, pt)
	}
	return api.Touch(id, act, pt)
}

func sendRemoteOrAPIKey(api gateway.API, in remoteInput, id string, k driver.Key) error {
	if in != nil {
		return in.Key(k)
	}
	return api.Key(id, k)
}
