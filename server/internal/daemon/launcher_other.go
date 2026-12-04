//go:build !windows

package daemon

// MigrateLegacyLauncher only has work to do on Windows, where Orbit 1.14 and earlier started at
// logon through wscript.exe and a VBScript.
func MigrateLegacyLauncher(exePath string) error {
	return nil
}
