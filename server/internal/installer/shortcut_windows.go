//go:build windows

package installer

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Shortcuts are written through the Shell's own COM object (IShellLinkW + IPersistFile) rather
// than a hidden PowerShell driving WScript.Shell: antivirus engines treat an executable that
// spawns hidden PowerShell as suspicious, and Windows Defender quarantined Orbit as a trojan.

var (
	modole32             = windows.NewLazySystemDLL("ole32.dll")
	procCoCreateInstance = modole32.NewProc("CoCreateInstance")

	// CLSID_ShellLink, IID_IShellLinkW and IID_IPersistFile from ShlGuid.h and ObjIdl.h.
	clsidShellLink  = windows.GUID{Data1: 0x00021401, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidIShellLinkW  = windows.GUID{Data1: 0x000214F9, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidIPersistFile = windows.GUID{Data1: 0x0000010B, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
)

const (
	clsctxInprocServer = 0x1
	sFalse             = 0x1        // S_FALSE: COM was already initialised on this thread
	rpcEChangedMode    = 0x80010106 // RPC_E_CHANGED_MODE: the thread is in another apartment
)

type iUnknownVtbl struct {
	QueryInterface uintptr
	AddRef         uintptr
	Release        uintptr
}

// iShellLinkWVtbl lists the methods of IShellLinkW in the order of ShObjIdl_core.h.
type iShellLinkWVtbl struct {
	iUnknownVtbl
	GetPath             uintptr
	GetIDList           uintptr
	SetIDList           uintptr
	GetDescription      uintptr
	SetDescription      uintptr
	GetWorkingDirectory uintptr
	SetWorkingDirectory uintptr
	GetArguments        uintptr
	SetArguments        uintptr
	GetHotkey           uintptr
	SetHotkey           uintptr
	GetShowCmd          uintptr
	SetShowCmd          uintptr
	GetIconLocation     uintptr
	SetIconLocation     uintptr
	SetRelativePath     uintptr
	Resolve             uintptr
	SetPath             uintptr
}

// iPersistFileVtbl lists the methods of IPersistFile (IPersist::GetClassID first) from ObjIdl.h.
type iPersistFileVtbl struct {
	iUnknownVtbl
	GetClassID    uintptr
	IsDirty       uintptr
	Load          uintptr
	Save          uintptr
	SaveCompleted uintptr
	GetCurFile    uintptr
}

type iShellLinkW struct{ vtbl *iShellLinkWVtbl }

type iPersistFile struct{ vtbl *iPersistFileVtbl }

func hresult(op string, r uintptr) error {
	if int32(r) < 0 {
		return fmt.Errorf("%s: HRESULT 0x%08X", op, uint32(r))
	}
	return nil
}

// createShortcut writes a .lnk at lnkPath that starts target in workDir.
func createShortcut(lnkPath, target, workDir, description string) error {
	// COM is initialised per OS thread, so the goroutine must not move while it is in use.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	uninit := true
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil {
		switch err {
		case syscall.Errno(sFalse):
			// Already initialised: still balanced by CoUninitialize.
		case syscall.Errno(rpcEChangedMode):
			uninit = false // a multithreaded apartment works as well
		default:
			return fmt.Errorf("CoInitializeEx: %w", err)
		}
	}
	if uninit {
		defer windows.CoUninitialize()
	}

	var link *iShellLinkW
	r, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidShellLink)),
		0,
		clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIShellLinkW)),
		uintptr(unsafe.Pointer(&link)),
	)
	if err := hresult("CoCreateInstance(ShellLink)", r); err != nil {
		return err
	}
	defer syscall.SyscallN(link.vtbl.Release, uintptr(unsafe.Pointer(link)))

	for _, set := range []struct {
		name   string
		method uintptr
		value  string
	}{
		{"IShellLinkW.SetPath", link.vtbl.SetPath, target},
		{"IShellLinkW.SetWorkingDirectory", link.vtbl.SetWorkingDirectory, workDir},
		{"IShellLinkW.SetDescription", link.vtbl.SetDescription, description},
	} {
		p, err := windows.UTF16PtrFromString(set.value)
		if err != nil {
			return fmt.Errorf("%s: %w", set.name, err)
		}
		r, _, _ := syscall.SyscallN(set.method, uintptr(unsafe.Pointer(link)), uintptr(unsafe.Pointer(p)))
		if err := hresult(set.name, r); err != nil {
			return err
		}
	}

	var file *iPersistFile
	r, _, _ = syscall.SyscallN(link.vtbl.QueryInterface,
		uintptr(unsafe.Pointer(link)),
		uintptr(unsafe.Pointer(&iidIPersistFile)),
		uintptr(unsafe.Pointer(&file)),
	)
	if err := hresult("QueryInterface(IPersistFile)", r); err != nil {
		return err
	}
	defer syscall.SyscallN(file.vtbl.Release, uintptr(unsafe.Pointer(file)))

	p, err := windows.UTF16PtrFromString(lnkPath)
	if err != nil {
		return fmt.Errorf("IPersistFile.Save: %w", err)
	}
	r, _, _ = syscall.SyscallN(file.vtbl.Save, uintptr(unsafe.Pointer(file)), uintptr(unsafe.Pointer(p)), 1)
	return hresult("IPersistFile.Save", r)
}
