package main

import (
	"context"
	"fmt"
	"sync/atomic"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/DIYgod/pinky/internal/remotepinky"
	"github.com/DIYgod/pinky/internal/secret"
	"github.com/DIYgod/pinky/ui"
)

// connectRemotePinky opens an MCP session to another computer's Pinky when
// device is a phone that computer holds. A nil session leaves the task on
// this computer. Approvals still appear in that Pinky.
func connectRemotePinky(ctx context.Context, cfg *atomic.Pointer[ui.Settings], version, device string) (*sdk.ClientSession, string, error) {
	id, ok := remotepinky.DecodeID(device)
	if !ok {
		return nil, "", nil
	}
	s := cfg.Load()
	if s == nil || !s.RemotePinky {
		return nil, "", fmt.Errorf("Pinky on another computer is turned off")
	}
	token, err := secret.Get(ctx, secret.System(), secret.RemotePinkyTokenAccount)
	if err != nil {
		return nil, "", err
	}
	cs, err := remotepinky.Connect(ctx, s.RemotePinkyURL, token, version, nil)
	if err != nil {
		return nil, "", err
	}
	return cs, id, nil
}
