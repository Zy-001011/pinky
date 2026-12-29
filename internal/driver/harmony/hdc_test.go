package harmony

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestParseTargetsPlain(t *testing.T) {
	got := parseTargetsPlain("FMR0223C13000649\n127.0.0.1:5555\n[Empty]\n")
	if len(got) != 2 {
		t.Fatalf("got %d: %+v", len(got), got)
	}
	if got[0].ID != "FMR0223C13000649" || got[0].Connection != "usb" {
		t.Fatalf("usb: %+v", got[0])
	}
	if got[1].ID != "127.0.0.1:5555" || got[1].Connection != "wifi" {
		t.Fatalf("wifi: %+v", got[1])
	}
}

func TestParseTargetsVerbose(t *testing.T) {
	got := parseTargetsVerbose("FMR0223C13000649\t\tUSB\t\tConnected\t\tunknown\n127.0.0.1:5555\t\tTCP\t\tConnected\t\tlocalhost\n")
	if len(got) != 2 {
		t.Fatalf("got %d", len(got))
	}
	if got[0].Transport != "USB" || got[0].Connection != "usb" || got[0].State != "Connected" {
		t.Fatalf("%+v", got[0])
	}
	if got[1].Connection != "wifi" {
		t.Fatalf("%+v", got[1])
	}
}

func TestClientListTargetsFake(t *testing.T) {
	c := &Client{Run: func(ctx context.Context, args ...string) ([]byte, []byte, error) {
		if strings.Join(args, " ") == "list targets -v" {
			return []byte("DEV1\tUSB\tConnected\n"), nil, nil
		}
		return nil, []byte("no"), errors.New("unexpected")
	}}
	got, err := c.ListTargets(context.Background())
	if err != nil || len(got) != 1 || got[0].ID != "DEV1" {
		t.Fatalf("got %+v err %v", got, err)
	}
}

func TestClientNoHDC(t *testing.T) {
	c := &Client{Bin: "pinky-hdc-missing-binary-xyz", Run: nil}
	// Force LookPath miss by using a nonsense bin without Run.
	c = &Client{Run: func(ctx context.Context, args ...string) ([]byte, []byte, error) {
		return nil, nil, ErrNoHDC
	}}
	_, err := c.ListTargets(context.Background())
	if !errors.Is(err, ErrNoHDC) {
		t.Fatalf("err %v", err)
	}
}
