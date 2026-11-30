//go:build windows

package githubprs

import (
	"os/exec"
	"syscall"
)

// hideWindow keeps gh from flashing a console window when the daemon runs without one.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}
