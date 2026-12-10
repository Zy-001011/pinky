//go:build !windows

package harmony

import "os/exec"

// hideWindow is for Windows.
func hideWindow(*exec.Cmd) {}
