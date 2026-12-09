package harmony

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// ErrNoHDC is returned when no hdc binary can be found.
var ErrNoHDC = errors.New("hdc not found on PATH (install HarmonyOS Device Connector / DevEco hdc)")

// Runner runs an hdc invocation: args are everything after the binary name.
// Tests inject a fake; production uses execHDC.
type Runner func(ctx context.Context, args ...string) (stdout, stderr []byte, err error)

// Client talks to phones through the hdc CLI.
type Client struct {
	// Bin is the hdc executable. Empty means look up "hdc" on PATH.
	Bin string
	// Run, when set, replaces the exec of Bin. Empty uses the real binary.
	Run Runner
}

func (c *Client) bin() string {
	if c != nil && c.Bin != "" {
		return c.Bin
	}
	return "hdc"
}

func (c *Client) runner() Runner {
	if c != nil && c.Run != nil {
		return c.Run
	}
	return c.execHDC
}

func (c *Client) execHDC(ctx context.Context, args ...string) (stdout, stderr []byte, err error) {
	bin := c.bin()
	if _, lookErr := exec.LookPath(bin); lookErr != nil {
		return nil, nil, ErrNoHDC
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	hideWindow(cmd)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err = cmd.Run()
	return out.Bytes(), errb.Bytes(), err
}

// run runs hdc with args and returns combined diagnostics on failure.
func (c *Client) run(ctx context.Context, args ...string) ([]byte, error) {
	out, errb, err := c.runner()(ctx, args...)
	if err == nil {
		return out, nil
	}
	msg := strings.TrimSpace(string(errb))
	if msg == "" {
		msg = strings.TrimSpace(string(out))
	}
	if errors.Is(err, ErrNoHDC) {
		return out, err
	}
	if msg == "" {
		return out, fmt.Errorf("hdc %s: %w", strings.Join(args, " "), err)
	}
	return out, fmt.Errorf("hdc %s: %s: %w", strings.Join(args, " "), msg, err)
}

// Target is one phone hdc lists.
type Target struct {
	ID         string // connect key
	Transport  string // USB, TCP, …
	State      string // Connected, …
	Connection string // "usb" or "wifi"
}

// ListTargets runs `hdc list targets -v` (falls back to bare list).
func (c *Client) ListTargets(ctx context.Context) ([]Target, error) {
	out, err := c.run(ctx, "list", "targets", "-v")
	if err != nil {
		// Older hdc builds lack -v.
		out, err = c.run(ctx, "list", "targets")
		if err != nil {
			return nil, err
		}
		return parseTargetsPlain(string(out)), nil
	}
	targets := parseTargetsVerbose(string(out))
	if len(targets) == 0 {
		return parseTargetsPlain(string(out)), nil
	}
	return targets, nil
}

func parseTargetsPlain(s string) []Target {
	var out []Target
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.EqualFold(line, "[Empty]") {
			continue
		}
		// First field is the connect key; ignore trailing noise.
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		id := fields[0]
		t := Target{ID: id, State: "Connected", Connection: guessConnection(id)}
		out = append(out, t)
	}
	return out
}

func parseTargetsVerbose(s string) []Target {
	var out []Target
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.EqualFold(line, "[Empty]") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		t := Target{ID: fields[0], Connection: guessConnection(fields[0])}
		if len(fields) > 1 {
			t.Transport = fields[1]
			if strings.EqualFold(fields[1], "TCP") || strings.Contains(fields[0], ":") {
				t.Connection = "wifi"
			} else if strings.EqualFold(fields[1], "USB") {
				t.Connection = "usb"
			}
		}
		if len(fields) > 2 {
			t.State = fields[2]
		} else {
			t.State = "Connected"
		}
		out = append(out, t)
	}
	return out
}

func guessConnection(id string) string {
	if strings.Contains(id, ":") {
		return "wifi"
	}
	return "usb"
}

// Shell runs `hdc -t id shell …` and returns stdout.
func (c *Client) Shell(ctx context.Context, id string, shellArgs ...string) ([]byte, error) {
	args := append([]string{"-t", id, "shell"}, shellArgs...)
	return c.run(ctx, args...)
}

// ShellText is Shell as a trimmed string.
func (c *Client) ShellText(ctx context.Context, id string, shellArgs ...string) (string, error) {
	out, err := c.Shell(ctx, id, shellArgs...)
	return strings.TrimSpace(string(out)), err
}

// FileRecv pulls remotePath from the phone to localPath.
func (c *Client) FileRecv(ctx context.Context, id, remotePath, localPath string) error {
	if err := os.MkdirAll(filepath.Dir(localPath), 0o755); err != nil {
		return err
	}
	_, err := c.run(ctx, "-t", id, "file", "recv", remotePath, localPath)
	return err
}


// FileSend pushes localPath to remotePath on the phone.
func (c *Client) FileSend(ctx context.Context, id, localPath, remotePath string) error {
	out, err := c.run(ctx, "-t", id, "file", "send", localPath, remotePath)
	if err != nil {
		return err
	}
	low := strings.ToLower(string(out))
	if strings.Contains(string(out), "[Fail]") || strings.Contains(low, "fail") {
		return fmt.Errorf("hdc file send: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

// Fport forwards a host TCP port to a device-side address (for example
// localabstract:scrcpy_grpc_socket). Create the forward only after the
// device socket exists; an early forward can point at nothing forever.
func (c *Client) Fport(ctx context.Context, id, local, remote string) error {
	out, err := c.run(ctx, "-t", id, "fport", local, remote)
	if err != nil {
		return err
	}
	if strings.Contains(string(out), "[Fail]") || strings.Contains(strings.ToLower(string(out)), "failed") {
		return fmt.Errorf("hdc fport: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

// RemoveFport drops a previous Fport mapping.
func (c *Client) RemoveFport(ctx context.Context, id, local, remote string) error {
	out, err := c.run(ctx, "-t", id, "fport", "rm", local, remote)
	if err != nil {
		return err
	}
	if strings.Contains(string(out), "[Fail]") {
		return fmt.Errorf("hdc fport rm: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

// StartBackground runs a device shell command in the background. Output is
// discarded. The redirect matters: hdc keeps the shell open while a child
// inherits its pipes, which would block until the daemon exits.
func (c *Client) StartBackground(ctx context.Context, id, command string) error {
	command = strings.TrimSpace(command)
	command = strings.TrimSpace(strings.TrimSuffix(command, "&"))
	command += " >/dev/null 2>&1 &"
	_, err := c.Shell(ctx, id, "sh", "-c", command)
	return err
}

// Available reports whether hdc can be run at all.
func (c *Client) Available(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_, err := c.run(ctx, "version")
	if errors.Is(err, ErrNoHDC) {
		return err
	}
	// Some builds print version to stdout and exit 0; others may error on
	// unknown subcommands. A missing binary is the only hard failure.
	if err != nil {
		if _, lookErr := exec.LookPath(c.bin()); lookErr != nil && c.Run == nil {
			return ErrNoHDC
		}
	}
	return nil
}
