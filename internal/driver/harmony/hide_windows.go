//go:build windows

package harmony

import (
	"os/exec"
	"syscall"
)

// hideWindow keeps a console program (hdc.exe) that a windowed Pinky runs
// from flashing a console window. Discovery calls hdc every few seconds.
func hideWindow(cmd *exec.Cmd) {
	const createNoWindow = 0x08000000
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow, HideWindow: true}
}
