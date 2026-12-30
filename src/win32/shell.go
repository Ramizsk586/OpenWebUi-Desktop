package win32

import (
	"net/url"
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

func isSafeExternalURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func openExternalURL(rawURL string) {
	if !isSafeExternalURL(rawURL) {
		return
	}
	verb, _ := syscall.UTF16PtrFromString("open")
	u, err := syscall.UTF16PtrFromString(rawURL)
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

type openFileNameW struct {
	lStructSize       uint32
	hwndOwner         uintptr
	hInstance         uintptr
	lpstrFilter       *uint16
	lpstrCustomFilter *uint16
	nMaxCustFilter    uint32
	nFilterIndex      uint32
	lpstrFile         *uint16
	nMaxFile          uint32
	lpstrFileTitle    *uint16
	nMaxFileTitle     uint32
	lpstrInitialDir   *uint16
	lpstrTitle        *uint16
	flags             uint32
	nFileOffset       uint16
	nFileExtension    uint16
	lpstrDefExt       *uint16
	lCustData         uintptr
	lpfnHook          uintptr
	lpTemplateName    *uint16
	pvReserved        uintptr
	dwReserved        uint32
	flagsEx           uint32
}

var (
	comdlg32             = syscall.NewLazyDLL("comdlg32.dll")
	procGetOpenFileNameW = comdlg32.NewProc("GetOpenFileNameW")
)

func browseExeFile(hwnd uintptr, title string) string {
	var buf [520]uint16
	// Double-null terminated filter string
	filter, _ := syscall.UTF16FromString("Executables (*.exe)\x00*.exe\x00All Files (*.*)\x00*.*\x00")
	t, _ := syscall.UTF16PtrFromString(title)
	const ofnFileMustExist = 0x00001000
	const ofnPathMustExist = 0x00000800
	const ofnNoChangeDir = 0x00000008
	ofn := openFileNameW{
		lStructSize: uint32(unsafe.Sizeof(openFileNameW{})),
		hwndOwner:   hwnd,
		lpstrFilter: &filter[0],
		lpstrFile:   &buf[0],
		nMaxFile:    uint32(len(buf)),
		lpstrTitle:  t,
		flags:       ofnFileMustExist | ofnPathMustExist | ofnNoChangeDir,
	}
	ret, _, _ := procGetOpenFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
	if ret == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:])
}

const (
	cfUnicodeText = 13
	gmemMoveable  = 0x0002
)

var (
	procOpenClipboard    = user32.NewProc("OpenClipboard")
	procCloseClipboard   = user32.NewProc("CloseClipboard")
	procEmptyClipboard   = user32.NewProc("EmptyClipboard")
	procGetClipboardData = user32.NewProc("GetClipboardData")
	procSetClipboardData = user32.NewProc("SetClipboardData")
	procGlobalAlloc      = kernel32.NewProc("GlobalAlloc")
	procGlobalLock       = kernel32.NewProc("GlobalLock")
	procGlobalUnlock     = kernel32.NewProc("GlobalUnlock")
	procGlobalFree       = kernel32.NewProc("GlobalFree")
	procRtlMoveMemory    = kernel32.NewProc("RtlMoveMemory")
)

func setClipboardText(hwnd uintptr, text string) bool {
	utf16, err := syscall.UTF16FromString(text)
	if err != nil {
		return false
	}
	byteLen := uintptr(len(utf16) * 2)
	hMem, _, _ := procGlobalAlloc.Call(gmemMoveable, byteLen)
	if hMem == 0 {
		return false
	}
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		procGlobalFree.Call(hMem)
		return false
	}
	procRtlMoveMemory.Call(ptr, uintptr(unsafe.Pointer(&utf16[0])), byteLen)
	procGlobalUnlock.Call(hMem)

	ok, _, _ := procOpenClipboard.Call(hwnd)
	if ok == 0 {
		procGlobalFree.Call(hMem)
		return false
	}
	defer procCloseClipboard.Call()
	procEmptyClipboard.Call()
	ret, _, _ := procSetClipboardData.Call(cfUnicodeText, hMem)
	if ret == 0 {
		procGlobalFree.Call(hMem)
		return false
	}
	return true
}

func getClipboardText(hwnd uintptr) string {
	ok, _, _ := procOpenClipboard.Call(hwnd)
	if ok == 0 {
		return ""
	}
	defer procCloseClipboard.Call()
	hData, _, _ := procGetClipboardData.Call(cfUnicodeText)
	if hData == 0 {
		return ""
	}
	ptr, _, _ := procGlobalLock.Call(hData)
	if ptr == 0 {
		return ""
	}
	defer procGlobalUnlock.Call(hData)
	// Read null-terminated UTF-16 string safely up to 4096 chars.
	const maxChars = 4096
	slice := unsafe.Slice((*uint16)(unsafe.Pointer(ptr)), maxChars)
	n := 0
	for n < maxChars && slice[n] != 0 {
		n++
	}
	return syscall.UTF16ToString(slice[:n])
}
