//go:build !windows

package companion

import "os/exec"

func hideWindow(*exec.Cmd) {}
