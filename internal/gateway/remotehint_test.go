package gateway

import (
	"context"
	"strings"
	"testing"
)

func TestRemoteDeviceHint(t *testing.T) {
	if got := remoteDeviceHint("pixel"); got != "" {
		t.Fatalf("local id: %q", got)
	}
	got := remoteDeviceHint("remote:f13b37cd4f63ac8ae5c62d6610d450657be787b5")
	if got == "" || !strings.Contains(got, "another computer") || !strings.Contains(got, "/mcp") {
		t.Fatalf("remote hint %q", got)
	}
	if got := remoteDeviceHint("  REMOTE:abc "); got == "" {
		t.Fatal("prefix should be case-insensitive")
	}
}

func TestConnectRejectsRemoteDeviceID(t *testing.T) {
	g, _ := newLogsGateway(t)
	s := g.OpenSession(agent)
	t.Cleanup(s.Close)
	res := s.Connect(context.Background(), ConnectRequest{Task: "Look", Device: "remote:abc123"})
	if res.Error != ErrInvalidArgument || !strings.Contains(res.Message, "another computer") || !strings.Contains(res.Message, "/mcp") {
		t.Fatalf("connect remote: %+v", res)
	}
}
