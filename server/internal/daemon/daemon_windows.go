//go:build windows

package daemon

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"orbit/internal/config"
)

const (
	runKeyPath    = `Software\Microsoft\Windows\CurrentVersion\Run`
	runKeyValName = "OrbitDaemon"
	// launcherFileName is the GUI-subsystem launcher (cmd/orbitw) shipped next to orbit.exe.
	// The Run key starts it at logon; it starts orbit.exe without a window.
	launcherFileName = "orbitw.exe"
	// legacyVBSFileName is the VBScript that Orbit 1.14 and earlier ran with wscript.exe from
	// the Run key. Windows Defender treats that pattern as malware, so it is no longer written.
	legacyVBSFileName = "orbit-daemon.vbs"
)

func getServiceTypeDescription() string {
	return "Inicio de Usuario (HKCU Run - orbitw.exe)"
}

// launcherPath returns where orbitw.exe should be: next to orbit.exe.
func launcherPath(exePath string) string {
	return filepath.Join(filepath.Dir(exePath), launcherFileName)
}

// runKeyValue is the command the Run key holds to start Orbit through the launcher.
func runKeyValue(launcher string) string {
	return `"` + launcher + `"`
}

func getLegacyVBSPath() string {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		appData = filepath.Join(os.Getenv("USERPROFILE"), "AppData", "Roaming")
	}
	return filepath.Join(appData, "Orbit", legacyVBSFileName)
}

// isLegacyRunValue reports whether a Run key value starts Orbit through wscript.exe and the VBS.
func isLegacyRunValue(val string) bool {
	v := strings.ToLower(val)
	return strings.Contains(v, "wscript") && strings.Contains(v, strings.ToLower(legacyVBSFileName))
}

// legacyVBSRun matches the line of the legacy VBS that starts orbit.exe:
//
//	WshShell.Run """C:\path\orbit.exe"" -no-open", 0, False
var legacyVBSRun = regexp.MustCompile(`(?i)WshShell\.Run\s+"""(.+?)""`)

// legacyVBSTarget returns the executable that a legacy VBS launcher starts, or "" if it has none.
// Some versions wrote the path with doubled backslashes; both spellings give the same path.
func legacyVBSTarget(vbs string) string {
	m := legacyVBSRun.FindStringSubmatch(vbs)
	if m == nil {
		return ""
	}
	p := m[1]
	for strings.Contains(p, `\\`) {
		p = strings.ReplaceAll(p, `\\`, `\`)
	}
	return filepath.Clean(p)
}

// shouldMigrateLegacyLauncher decides whether to point the Run key at orbitw.exe instead of the
// legacy VBS. Only the executable that the VBS starts may migrate, and only when its launcher
// exists: a development build running from another folder must never take over the autostart
// entry of the installed Orbit.
func shouldMigrateLegacyLauncher(runVal, vbs, exePath string, launcherExists bool) bool {
	if !launcherExists || !isLegacyRunValue(runVal) {
		return false
	}
	target := legacyVBSTarget(vbs)
	return target != "" && strings.EqualFold(target, filepath.Clean(exePath))
}

// MigrateLegacyLauncher replaces the wscript.exe + VBS autostart entry of Orbit 1.14 and earlier
// with orbitw.exe. It does nothing unless that entry starts exePath and orbitw.exe sits next to it
// (an update through the in-app updater of 1.14 or earlier does not bring orbitw.exe; the next
// one does).
func MigrateLegacyLauncher(exePath string) error {
	exePath, _ = filepath.Abs(filepath.Clean(exePath))

	k, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return nil
	}
	defer k.Close()

	runVal, _, err := k.GetStringValue(runKeyValName)
	if err != nil || !isLegacyRunValue(runVal) {
		return nil
	}

	vbsPath := getLegacyVBSPath()
	vbs, err := os.ReadFile(vbsPath)
	if err != nil {
		return nil
	}

	launcher := launcherPath(exePath)
	_, statErr := os.Stat(launcher)
	if !shouldMigrateLegacyLauncher(runVal, string(vbs), exePath, statErr == nil) {
		return nil
	}

	if err := k.SetStringValue(runKeyValName, runKeyValue(launcher)); err != nil {
		return fmt.Errorf("error actualizando el autoarranque a %s: %w", launcherFileName, err)
	}
	_ = os.Remove(vbsPath)
	return nil
}

func isServiceInstalled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()

	val, _, err := k.GetStringValue(runKeyValName)
	if err != nil || val == "" {
		return false
	}
	return true
}

// Install registers Orbit to automatically launch silently on user logon
func Install(cfg *config.Config, exePath string) error {
	if exePath == "" {
		var err error
		exePath, err = os.Executable()
		if err != nil {
			return err
		}
	}
	exePath, _ = filepath.Abs(filepath.Clean(exePath))

	launcher := launcherPath(exePath)
	if _, err := os.Stat(launcher); err != nil {
		return fmt.Errorf("no se encontró %s junto a %s: reinstala Orbit con el instalador o compílalo con scripts\\build-windows.ps1", launcherFileName, exePath)
	}

	// Register in HKCU\Software\Microsoft\Windows\CurrentVersion\Run
	k, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("error abriendo clave de registro Run: %w", err)
	}
	defer k.Close()

	if err := k.SetStringValue(runKeyValName, runKeyValue(launcher)); err != nil {
		return fmt.Errorf("error guardando valor de registro en Run: %w", err)
	}

	// The VBS launcher of older versions is no longer referenced
	_ = os.Remove(getLegacyVBSPath())

	// If not currently running, launch it right now
	port := cfg.Port
	if port == "" {
		port = "8080"
	}
	if findPIDOnPort(port) == 0 {
		_ = Start(cfg, exePath)
	}

	return nil
}

// Uninstall unregisters the background service and stops the running daemon
func Uninstall(cfg *config.Config) error {
	// 1. Stop running daemon
	_ = Stop(cfg)

	// 2. Remove registry entry
	k, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.QUERY_VALUE|registry.SET_VALUE)
	if err == nil {
		defer k.Close()
		_ = k.DeleteValue(runKeyValName)
	}

	// 3. Remove the VBScript launcher left by older versions
	_ = os.Remove(getLegacyVBSPath())

	return nil
}

// Start launches the daemon in background without any console window
func Start(cfg *config.Config, exePath string) error {
	port := cfg.Port
	if port == "" {
		port = "8080"
	}

	// Check if already running
	if pid := findPIDOnPort(port); pid > 0 {
		return fmt.Errorf("Orbit Daemon ya está ejecutándose en el puerto %s (PID: %d)", port, pid)
	}

	if exePath == "" {
		var err error
		exePath, err = os.Executable()
		if err != nil {
			return err
		}
	}
	exePath, _ = filepath.Abs(filepath.Clean(exePath))
	exeDir := filepath.Dir(exePath)

	// CREATE_NO_WINDOW gives orbit.exe a hidden console that the terminals and tools it spawns
	// inherit, so none of them opens a window.
	cmd := exec.Command(exePath, "-no-open")
	cmd.Dir = exeDir
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000 | 0x00000200, // CREATE_NO_WINDOW | CREATE_NEW_PROCESS_GROUP
	}

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("error al iniciar proceso en segundo plano: %w", err)
	}

	// Poll health endpoint for up to 3 seconds to confirm startup
	client := &http.Client{Timeout: 300 * time.Millisecond}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(200 * time.Millisecond)
		resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%s/api/health", port))
		if err == nil && resp.StatusCode == http.StatusOK {
			_ = resp.Body.Close()
			return nil
		}
		if resp != nil {
			_ = resp.Body.Close()
		}
	}

	return nil
}

// Stop terminates the running daemon process on the configured port
func Stop(cfg *config.Config) error {
	port := cfg.Port
	if port == "" {
		port = "8080"
	}

	pid := findPIDOnPort(port)
	if pid == 0 {
		return fmt.Errorf("no se encontró ningún proceso de Orbit escuchando en el puerto %s", port)
	}

	// The port may belong to another program (a dev server on 8080, say), and the uninstaller
	// runs this with nobody watching: only ever stop Orbit itself.
	if img := processImagePath(pid); !isOrbitImage(img) {
		name := filepath.Base(img)
		if img == "" {
			name = "otro proceso"
		}
		return fmt.Errorf("el puerto %s lo usa %s (PID %d), no Orbit: no se detuvo", port, name, pid)
	}

	killCmd := exec.Command("taskkill", "/F", "/PID", strconv.Itoa(pid))
	killCmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	if err := killCmd.Run(); err != nil {
		return fmt.Errorf("error terminando proceso con PID %d: %w", pid, err)
	}

	// Wait up to 2 seconds for port to clear
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(150 * time.Millisecond)
		if findPIDOnPort(port) == 0 {
			return nil
		}
	}

	return nil
}

// processImagePath returns the full path of the executable a process runs, or "" if it cannot be
// read (the process exited, or it belongs to another user or runs elevated).
func processImagePath(pid int) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)

	buf := make([]uint16, windows.MAX_LONG_PATH)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:size])
}

// isOrbitImage reports whether an executable is one of Orbit's binaries: orbit.exe,
// remotepc-server.exe, a development build such as orbit-dev.exe, or a backup left by the
// updater (orbit.exe.old) that a daemon started before an update still runs from.
func isOrbitImage(path string) bool {
	if path == "" {
		return false
	}
	name := strings.ToLower(filepath.Base(path))
	if !strings.Contains(name, ".exe") {
		return false
	}
	return strings.HasPrefix(name, "orbit") || strings.HasPrefix(name, "remotepc-server")
}

func findPIDOnPort(port string) int {
	out, err := exec.Command("netstat", "-ano").Output()
	if err != nil {
		return 0
	}

	target := fmt.Sprintf(":%s", port)
	lines := strings.Split(string(out), "\n")
	myPID := os.Getpid()

	for _, line := range lines {
		if strings.Contains(line, target) && strings.Contains(line, "LISTENING") {
			fields := strings.Fields(line)
			if len(fields) >= 5 {
				pidStr := fields[len(fields)-1]
				if pid, err := strconv.Atoi(pidStr); err == nil && pid > 4 && pid != myPID {
					return pid
				}
			}
		}
	}
	return 0
}
