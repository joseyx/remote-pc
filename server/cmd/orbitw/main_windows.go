//go:build windows

// Command orbitw starts Orbit in the background without opening a window.
//
// It is built for the GUI subsystem (-ldflags "-H=windowsgui"), so Windows gives it no console
// when the HKCU Run key starts it at logon. It launches orbit.exe from its own folder with
// CREATE_NO_WINDOW, the same way `orbit service start` does: orbit.exe keeps a hidden console
// that the terminals and tools it spawns inherit, so none of them flashes a window.
//
// It replaces the wscript.exe + VBScript launcher of Orbit 1.14 and earlier. Antivirus engines
// associate a script host started from a Run key with malware, and Windows Defender quarantined
// Orbit for it.
//
// Arguments are passed to orbit.exe unchanged; with none it gets -no-open.
package main

//go:generate go run github.com/tc-hib/go-winres@v0.3.3 make --in winres/winres.json --out rsrc --arch amd64

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

const (
	createNoWindow        = 0x08000000
	createNewProcessGroup = 0x00000200
)

func main() {
	exe, err := os.Executable()
	if err != nil {
		os.Exit(1)
	}
	dir := filepath.Dir(exe)

	args := os.Args[1:]
	if len(args) == 0 {
		args = []string{"-no-open"}
	}

	cmd := exec.Command(filepath.Join(dir, "orbit.exe"), args...)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow | createNewProcessGroup,
	}
	if err := cmd.Start(); err != nil {
		os.Exit(1)
	}
	_ = cmd.Process.Release()
}
