package win32

import (
	"syscall"
	"unsafe"
)

type notifyIconDataW struct {
	cbSize           uint32
	hwnd             uintptr
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            uintptr
	szTip            [128]uint16
}

var trayAdded bool

func addTrayIcon(hwnd, icon uintptr) {
	if trayAdded || hwnd == 0 {
		return
	}
	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hwnd = hwnd
	nid.uID = 1
	nid.uFlags = nifMessage | nifIcon | nifTip
	nid.uCallbackMessage = wmAppTray
	nid.hIcon = icon
	tip, _ := syscall.UTF16FromString("OpenWebUi")
	copy(nid.szTip[:], tip)
	ret, _, _ := procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
	if ret != 0 {
		trayAdded = true
	}
}

func removeTrayIcon(hwnd uintptr) {
	if !trayAdded {
		return
	}
	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hwnd = hwnd
	nid.uID = 1
	procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
	trayAdded = false
}

func showTrayMenu(hwnd uintptr) {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)

	openTxt, _ := syscall.UTF16PtrFromString("Open OpenWebUi")
	stopTxt, _ := syscall.UTF16PtrFromString("Stop Server")
	exitTxt, _ := syscall.UTF16PtrFromString("Exit")
	procAppendMenuW.Call(menu, mfString, menuIDTrayOpen, uintptr(unsafe.Pointer(openTxt)))
	procAppendMenuW.Call(menu, mfString, menuIDTrayStop, uintptr(unsafe.Pointer(stopTxt)))
	procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	procAppendMenuW.Call(menu, mfString, menuIDTrayExit, uintptr(unsafe.Pointer(exitTxt)))

	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWindow.Call(hwnd)
	cmd, _, _ := procTrackPopupMenu.Call(menu, tpmRightButton|tpmReturnCmd, uintptr(pt.x), uintptr(pt.y), 0, hwnd, 0)
	procPostMessageW.Call(hwnd, wmNull, 0, 0)
	switch cmd {
	case menuIDTrayOpen:
		procShowWindow.Call(hwnd, swRestore)
		procSetForegroundWindow.Call(hwnd)
	case menuIDTrayStop:
		stopServerAndReset(hwnd)
	case menuIDTrayExit:
		removeTrayIcon(hwnd)
		procPostMessageW.Call(hwnd, wmClose, 1, 0)
	}
}
