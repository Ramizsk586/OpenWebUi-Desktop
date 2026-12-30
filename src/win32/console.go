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

func clearPendingLogs() {
	logMu.Lock()
	logQueue = nil
	logMu.Unlock()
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

	// Never send WM_SETREDRAW(1) to a hidden window: Windows sets WS_VISIBLE on it,
	// which places the invisible RICHEDIT50W console over WebView2 and steals mouse input.
	vis, _, _ := procIsWindowVisible.Call(consoleHwnd)
	consoleVisible := vis != 0
	batchRedraw := consoleVisible && len(lines) > 3
	if batchRedraw {
		procSendMessageW.Call(consoleHwnd, wmSetRedraw, 0, 0)
	}

	var cf charFormat2W
	cf.cbSize = uint32(unsafe.Sizeof(cf))
	cf.dwMask = cfmColor

	// Coalesce consecutive lines sharing the same color to cut SendMessage overhead.
	var sb strings.Builder
	var curColor uint32
	flushChunk := func() {
		if sb.Len() == 0 {
			return
		}
		cf.crTextColor = curColor
		if utf16, err := syscall.UTF16PtrFromString(sb.String()); err == nil {
			procSendMessageW.Call(consoleHwnd, emSetSel, ^uintptr(0), ^uintptr(0))
			procSendMessageW.Call(consoleHwnd, emSetCharFormat, scfSelection, uintptr(unsafe.Pointer(&cf)))
			procSendMessageW.Call(consoleHwnd, emReplaceSel, 0, uintptr(unsafe.Pointer(utf16)))
		}
		sb.Reset()
	}

	for i, line := range lines {
		c := lineColor(line)
		if i == 0 {
			curColor = c
		} else if c != curColor {
			flushChunk()
			curColor = c
		}
		sb.WriteString(line)
		sb.WriteString("\r\n")
	}
	flushChunk()

	if consoleVisible {
		procSendMessageW.Call(consoleHwnd, emScrollCaret, 0, 0)
		if batchRedraw {
			procSendMessageW.Call(consoleHwnd, wmSetRedraw, 1, 0)
			procInvalidateRect.Call(consoleHwnd, 0, 1)
		}
	}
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
