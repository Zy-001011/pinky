package ui

import (
	"context"
	"errors"
	"fmt"
	"time"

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
	if remotepinky.IsRemote(id) {
		return errRemoteNoStream
	}
	return api.Touch(id, act, pt)
}

// sendRemoteOrAPIKey presses k. On a phone held by another Pinky, Back and
// Home go over the live screen when it is connected; every other key, and
// Back or Home without the live screen, goes over POST /person (person).
func sendRemoteOrAPIKey(api gateway.API, in remoteInput, id string, k driver.Key, person func() error) error {
	if remotepinky.IsRemote(id) {
		if in != nil && streamKey(k) {
			return in.Key(k)
		}
		return person()
	}
	if in != nil {
		return in.Key(k)
	}
	return api.Key(id, k)
}

// remotePerson asks the other Pinky to do what the person did on a phone
// it holds, over POST /person with the saved Remote agents URL and the
// agent token from the keychain, as remote logs do. id is the remote:
// prefixed id. It never reaches this computer's gateway, which does not
// know the phone ("unknown device").
func (a *app) remotePerson(id, action, text string, key driver.Key) error {
	raw, ok := remotepinky.DecodeID(id)
	if !ok {
		return fmt.Errorf("remotepinky: %s is not a phone on another computer", id)
	}
	store := a.secrets()
	if !secret.Supported(store) {
		return fmt.Errorf("this computer can't read the agent token from a keychain")
	}
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	token, err := secret.Get(ctx, store, secret.RemotePinkyTokenAccount)
	if err != nil {
		return err
	}
	return remotepinky.Person(ctx, a.settings.RemotePinkyURL, token, raw, action, text, key, nil)
}

// personText types text on a phone, on the other computer when the phone
// is held there.
func (a *app) personText(id, text string) error {
	if remotepinky.IsRemote(id) {
		return a.remotePerson(id, remotepinky.PersonText, text, "")
	}
	return a.api.Text(id, text)
}

// personHandBack hands a phone back to its agent, on the other computer
// when the phone is held there.
func (a *app) personHandBack(id string) error {
	if remotepinky.IsRemote(id) {
		return a.remotePerson(id, remotepinky.PersonHandBack, "", "")
	}
	return a.api.HandBack(id, "")
}

// personTakeOver takes a phone over, on the other computer when the phone
// is held there.
func (a *app) personTakeOver(id string) error {
	if remotepinky.IsRemote(id) {
		return a.remotePerson(id, remotepinky.PersonTakeOver, "", "")
	}
	return a.api.TakeOver(id)
}

// personStop stops the task on a phone. The other computer's tasks are
// stopped there, not from here.
func (a *app) personStop(id string) error {
	if remotepinky.IsRemote(id) {
		return errRemoteStop
	}
	return a.api.Stop(id)
}

var (
	// errRemoteNoStream is a touch on a remote phone whose live screen is
	// not connected: the touch has nowhere to go, and this computer's
	// gateway does not know the phone.
	errRemoteNoStream = errors.New("the live screen of the phone on the other computer is not connected; wait for the picture and try again")
	// errRemoteStop is Stop on a remote phone.
	errRemoteStop = errors.New("stop the task on the computer that holds the phone")
	// errRemoteUnlock is Unlock on a remote phone.
	errRemoteUnlock = errors.New("unlock the phone on the computer that holds it")
)

// streamKey reports whether the live-screen WebSocket of another Pinky
// carries k: only Back and Home.
func streamKey(k driver.Key) bool {
	return k == driver.KeyBack || k == driver.KeyHome
}
