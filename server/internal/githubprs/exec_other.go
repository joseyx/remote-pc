//go:build !windows

package githubprs

import "os/exec"

func hideWindow(cmd *exec.Cmd) {}
