package win32

import (
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"openwebui-desktop/src/theme"
)

var (
	consoleHwnd uintptr
	consoleFont uintptr
	logMu       sync.Mutex
	logQueue    []string
)

func enqueueLog(line string) {
	logMu.Lock()
	logQueue = append(logQueue, line)
	logMu.Unlock()
	if mainHwnd != 0 {
		procPostMessageW.Call(mainHwnd, wmAppLog, 0, 0)
	}
}

func lineColor(line string) uint32 {
	upper := strings.ToUpper(line)
	switch {
	case strings.Contains(upper, "[ERROR]") || strings.Contains(upper, "ERROR:") || strings.Contains(upper, "FAILED") || strings.Contains(upper, "TRACEBACK"):
		return theme.Red
	case strings.Contains(upper, "[WARN") || strings.Contains(upper, "WARNI") || strings.Contains(upper, "WARNING"):
		return theme.Yellow
	case strings.Contains(upper, "[OK]") || strings.Contains(upper, "200 OK") || strings.Contains(upper, "SERVER IS READY"):
		return theme.Green
	case strings.Contains(upper, "[INFO]") || strings.Contains(upper, "INFO ") || strings.Contains(upper, "INFO:"):
		return theme.Blue
	default:
		return theme.Text
	}
}

func flushLogs() {
	if consoleHwnd == 0 {
		return
	}
	logMu.Lock()
	if len(logQueue) == 0 {
		logMu.Unlock()
		return
	}
	lines := logQueue
	logQueue = nil
	logMu.Unlock()

	var cf charFormat2W
	cf.cbSize = uint32(unsafe.Sizeof(cf))
	cf.dwMask = cfmColor

	for _, line := range lines {
		cf.crTextColor = lineColor(line)
		utf16, err := syscall.UTF16PtrFromString(line + "\r\n")
		if err != nil {
			continue
		}
		procSendMessageW.Call(consoleHwnd, emSetSel, ^uintptr(0), ^uintptr(0))
		procSendMessageW.Call(consoleHwnd, emSetCharFormat, scfSelection, uintptr(unsafe.Pointer(&cf)))
		procSendMessageW.Call(consoleHwnd, emReplaceSel, 0, uintptr(unsafe.Pointer(utf16)))
	}
	procSendMessageW.Call(consoleHwnd, emScrollCaret, 0, 0)
}

func createConsole(hwnd uintptr) {
	if consoleHwnd != 0 {
		return
	}
	_ = msftedit.Load()
	editClass, _ := syscall.UTF16PtrFromString("RICHEDIT50W")
	var cr rect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr)))

	w := cr.right - consolePad*2
	h := cr.bottom - titleBarHeight - consolePad*2
	if w < 10 {
		w = 10
	}
	if h < 10 {
		h = 10
	}

	consoleHwnd, _, _ = procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(editClass)),
		0,
		wsChild|wsVisible|esMultiline|esAutoVScroll|esReadOnly,
		uintptr(consolePad),
		uintptr(titleBarHeight+consolePad),
		uintptr(w),
		uintptr(h),
		hwnd,
		0,
		hInstance,
		0,
	)
	if consoleHwnd != 0 {
		procSendMessageW.Call(consoleHwnd, emSetBkgndColor, 0, uintptr(theme.Terminal))
		procSendMessageW.Call(consoleHwnd, emSetLimitText, 0, 0)
		if consoleFont != 0 {
			procSendMessageW.Call(consoleHwnd, wmSetFont, consoleFont, 1)
		}
	}
}

func layoutConsole(hwnd uintptr) {
	if consoleHwnd == 0 {
		return
	}
	var cr rect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr)))
	w := cr.right - consolePad*2
	h := cr.bottom - titleBarHeight - consolePad*2
	if w < 10 {
		w = 10
	}
	if h < 10 {
		h = 10
	}
	procMoveWindow.Call(consoleHwnd, consolePad, titleBarHeight+consolePad, uintptr(w), uintptr(h), 1)
}
