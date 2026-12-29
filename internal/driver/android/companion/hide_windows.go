//go:build windows

package companion

import (
	"os/exec"
	"syscall"
)

// hideWindow keeps adb.exe from flashing a console window when Pinky runs it.
func hideWindow(cmd *exec.Cmd) {
	const createNoWindow = 0x08000000
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow, HideWindow: true}
}
