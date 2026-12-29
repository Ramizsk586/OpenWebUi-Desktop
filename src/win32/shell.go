package win32

import (
	"syscall"
	"unsafe"
)

type browseInfoW struct {
	hwndOwner      uintptr
	pidlRoot       uintptr
	pszDisplayName *uint16
	lpszTitle      *uint16
	ulFlags        uint32
	lpfn           uintptr
	lParam         uintptr
	iImage         int32
}

var instanceMutex uintptr

func acquireSingleInstance() bool {
	name, _ := syscall.UTF16PtrFromString("Global\\OpenWebUiDesktopSingleInstance")
	h, _, _ := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(name)))
	lastErr, _, _ := procGetLastError.Call()
	if h != 0 && lastErr == errorAlreadyExists {
		cls, _ := syscall.UTF16PtrFromString("OpenWebUiWindowClass")
		existing, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(cls)), 0)
		if existing != 0 {
			procShowWindow.Call(existing, swRestore)
			procSetForegroundWindow.Call(existing)
		}
		return false
	}
	instanceMutex = h
	return true
}

func openExternalURL(url string) {
	verb, _ := syscall.UTF16PtrFromString("open")
	u, err := syscall.UTF16PtrFromString(url)
	if err != nil {
		return
	}
	procShellExecuteW.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(u)), 0, 0, swShowNormal)
}

func browseFolder(hwnd uintptr, title string) string {
	var displayName [260]uint16
	t, _ := syscall.UTF16PtrFromString(title)
	bi := browseInfoW{
		hwndOwner:      hwnd,
		pszDisplayName: &displayName[0],
		lpszTitle:      t,
		ulFlags:        bifReturnOnlyFSDirs | bifNewDialogStyle,
	}
	pidl, _, _ := procSHBrowseForFolderW.Call(uintptr(unsafe.Pointer(&bi)))
	if pidl == 0 {
		return ""
	}
	defer procCoTaskMemFree.Call(pidl)
	var pathBuf [260]uint16
	ret, _, _ := procSHGetPathFromIDListW.Call(pidl, uintptr(unsafe.Pointer(&pathBuf[0])))
	if ret == 0 {
		return ""
	}
	return syscall.UTF16ToString(pathBuf[:])
}
