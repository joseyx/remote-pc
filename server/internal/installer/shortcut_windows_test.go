//go:build windows

package installer

import (
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// readShortcut loads a .lnk through IShellLinkW and returns its target, working directory and
// description. The file format stores paths in pieces (an ID list, a volume or network share plus
// a suffix), so reading it back through the Shell is the reliable check.
func readShortcut(t *testing.T, lnkPath string) (target, workDir, description string) {
	t.Helper()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err == nil || err == syscall.Errno(sFalse) {
		defer windows.CoUninitialize()
	}

	var link *iShellLinkW
	r, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidShellLink)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIShellLinkW)), uintptr(unsafe.Pointer(&link)),
	)
	if err := hresult("CoCreateInstance(ShellLink)", r); err != nil {
		t.Fatal(err)
	}
	defer syscall.SyscallN(link.vtbl.Release, uintptr(unsafe.Pointer(link)))

	var file *iPersistFile
	r, _, _ = syscall.SyscallN(link.vtbl.QueryInterface, uintptr(unsafe.Pointer(link)),
		uintptr(unsafe.Pointer(&iidIPersistFile)), uintptr(unsafe.Pointer(&file)))
	if err := hresult("QueryInterface(IPersistFile)", r); err != nil {
		t.Fatal(err)
	}
	defer syscall.SyscallN(file.vtbl.Release, uintptr(unsafe.Pointer(file)))

	p, _ := windows.UTF16PtrFromString(lnkPath)
	r, _, _ = syscall.SyscallN(file.vtbl.Load, uintptr(unsafe.Pointer(file)), uintptr(unsafe.Pointer(p)), 0) // STGM_READ
	if err := hresult("IPersistFile.Load", r); err != nil {
		t.Fatal(err)
	}

	// The buffer address is converted to uintptr inside each SyscallN call: only there does Go keep
	// the buffer alive and in place for the duration of the call.
	get := func(name string, method uintptr, getPath bool) string {
		buf := make([]uint16, windows.MAX_PATH)
		var r uintptr
		if getPath {
			// GetPath(pszFile, cch, pfd = NULL, fFlags = 0)
			r, _, _ = syscall.SyscallN(method, uintptr(unsafe.Pointer(link)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, 0)
		} else {
			r, _, _ = syscall.SyscallN(method, uintptr(unsafe.Pointer(link)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		}
		if err := hresult(name, r); err != nil {
			t.Fatal(err)
		}
		return windows.UTF16ToString(buf)
	}
	target = get("IShellLinkW.GetPath", link.vtbl.GetPath, true)
	workDir = get("IShellLinkW.GetWorkingDirectory", link.vtbl.GetWorkingDirectory, false)
	description = get("IShellLinkW.GetDescription", link.vtbl.GetDescription, false)
	return target, workDir, description
}

func sameFile(a, b string) bool {
	fa, errA := os.Stat(a)
	fb, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(fa, fb)
}

func newTarget(t *testing.T) (dir, target string) {
	t.Helper()
	dir = t.TempDir()
	target = filepath.Join(dir, "orbit.exe")
	if err := os.WriteFile(target, []byte("MZ"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir, target
}

func TestCreateShortcut(t *testing.T) {
	dir, target := newTarget(t)
	lnk := filepath.Join(dir, "Orbit.lnk")

	if err := createShortcut(lnk, target, dir, "Orbit test shortcut"); err != nil {
		t.Fatalf("createShortcut: %v", err)
	}

	// The Shell may hand back the long form of a path given in 8.3 form (C:\Users\RUNNER~1 on
	// GitHub runners), so compare the files rather than the strings.
	gotTarget, gotDir, gotDesc := readShortcut(t, lnk)
	if !sameFile(gotTarget, target) {
		t.Errorf("target = %q, want %q", gotTarget, target)
	}
	if !sameFile(gotDir, dir) {
		t.Errorf("working directory = %q, want %q", gotDir, dir)
	}
	if gotDesc != "Orbit test shortcut" {
		t.Errorf("description = %q, want %q", gotDesc, "Orbit test shortcut")
	}
}

// Creating it twice checks that COM is released and uninitialised cleanly, and that an existing
// shortcut is overwritten.
func TestCreateShortcutTwice(t *testing.T) {
	dir, target := newTarget(t)
	lnk := filepath.Join(dir, "Orbit.lnk")
	for i, desc := range []string{"first", "second"} {
		if err := createShortcut(lnk, target, dir, desc); err != nil {
			t.Fatalf("createShortcut #%d: %v", i+1, err)
		}
	}
	if _, _, desc := readShortcut(t, lnk); desc != "second" {
		t.Errorf("description = %q, want the second write", desc)
	}
}
