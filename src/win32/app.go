package win32

import (
	"log"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"openwebui-desktop/src/config"
	"openwebui-desktop/src/env"
	"openwebui-desktop/src/server"
	"openwebui-desktop/src/theme"
)

var (
	windowReady   bool
	hoveredBtn    int
	pressedBtn    int
	trackingLeave bool
	titleFont     uintptr
	startFont     uintptr
	terminalBrush uintptr
	hInstance     uintptr
	mainHwnd      uintptr
	appIcon       uintptr
	consoleMode   bool

	detectMu      sync.Mutex
	detectResult  = env.Result{Message: "Searching for Conda & Open WebUI..."}
	previewStep   int // 0=off, 1=no conda, 2=conda found / no openwebui env
	showingLog    bool
)

func isMaximized(hwnd uintptr) bool {
	ret, _, _ := procIsZoomed.Call(hwnd)
	return ret != 0
}

func invalidateAll(hwnd uintptr) {
	procInvalidateRect.Call(hwnd, 0, 0)
}

func drawLine(hdc uintptr, x1, y1, x2, y2 int32) {
	procMoveToEx.Call(hdc, uintptr(x1), uintptr(y1), 0)
	procLineTo.Call(hdc, uintptr(x2), uintptr(y2))
}

func fillSolidRect(hdc uintptr, rc rect, color uint32) {
	brush, _, _ := procCreateSolidBrush.Call(uintptr(color))
	procFillRect.Call(hdc, uintptr(unsafe.Pointer(&rc)), brush)
	procDeleteObject.Call(brush)
}

func saveWinState(hwnd uintptr) {
	var wp windowPlacement
	wp.length = uint32(unsafe.Sizeof(wp))
	if ret, _, _ := procGetWindowPlacement.Call(hwnd, uintptr(unsafe.Pointer(&wp))); ret == 0 {
		return
	}
	config.SaveWindowState(config.WindowState{
		X:         wp.rcNormalPosition.left,
		Y:         wp.rcNormalPosition.top,
		Width:     wp.rcNormalPosition.right - wp.rcNormalPosition.left,
		Height:    wp.rcNormalPosition.bottom - wp.rcNormalPosition.top,
		Maximized: wp.showCmd == swShowMaximized,
	})
}

func buttonRect(clientW, clientH int32, btn int) rect {
	switch btn {
	case btnClose:
		return rect{left: clientW - captionBtnW, top: 0, right: clientW, bottom: titleBarHeight}
	case btnMax:
		return rect{left: clientW - captionBtnW*2, top: 0, right: clientW - captionBtnW, bottom: titleBarHeight}
	case btnMin:
		return rect{left: clientW - captionBtnW*3, top: 0, right: clientW - captionBtnW*2, bottom: titleBarHeight}
	case btnStart:
		bodyH := clientH - titleBarHeight
		cx := clientW / 2
		cy := titleBarHeight + bodyH/2
		return rect{left: cx - startBtnW/2, top: cy - startBtnH/2, right: cx + startBtnW/2, bottom: cy + startBtnH/2}
	case btnSettings:
		return rect{
			left:   clientW - settingsBtnPad - settingsBtnSize,
			top:    titleBarHeight + settingsBtnPad,
			right:  clientW - settingsBtnPad,
			bottom: titleBarHeight + settingsBtnPad + settingsBtnSize,
		}
	case btnBrowse:
		bodyH := clientH - titleBarHeight
		cx := clientW / 2
		cy := titleBarHeight + bodyH/2 + 34
		return rect{left: cx - 165, top: cy - 20, right: cx - 10, bottom: cy + 20}
	case btnInstall:
		bodyH := clientH - titleBarHeight
		cx := clientW / 2
		cy := titleBarHeight + bodyH/2 + 34
		return rect{left: cx + 10, top: cy - 20, right: cx + 165, bottom: cy + 20}
	default:
		return rect{}
	}
}

func hitTestButton(clientW, clientH, x, y int32) int {
	if y >= 0 && y < titleBarHeight {
		if x >= clientW-captionBtnW && x < clientW {
			return btnClose
		}
		if x >= clientW-captionBtnW*2 && x < clientW-captionBtnW {
			return btnMax
		}
		if x >= clientW-captionBtnW*3 && x < clientW-captionBtnW*2 {
			return btnMin
		}
		return btnNone
	}
	if !consoleMode {
		gr := buttonRect(clientW, clientH, btnSettings)
		if x >= gr.left && x < gr.right && y >= gr.top && y < gr.bottom {
			return btnSettings
		}
		detectMu.Lock()
		ready := detectResult.Ready && previewStep == 0
		detectMu.Unlock()
		if ready {
			sr := buttonRect(clientW, clientH, btnStart)
			if x >= sr.left && x < sr.right && y >= sr.top && y < sr.bottom {
				return btnStart
			}
		} else {
			br := buttonRect(clientW, clientH, btnBrowse)
			if x >= br.left && x < br.right && y >= br.top && y < br.bottom {
				return btnBrowse
			}
			ir := buttonRect(clientW, clientH, btnInstall)
			if x >= ir.left && x < ir.right && y >= ir.top && y < ir.bottom {
				return btnInstall
			}
		}
	}
	return btnNone
}

func toggleConsoleView(hwnd uintptr) {
	if !webMode || consoleHwnd == 0 || webHostHwnd == 0 {
		return
	}
	showingLog = !showingLog
	if showingLog {
		procShowWindow.Call(webHostHwnd, swHide)
		procShowWindow.Call(consoleHwnd, swShow)
		layoutConsole(hwnd)
	} else {
		procShowWindow.Call(consoleHwnd, swHide)
		procShowWindow.Call(webHostHwnd, swShow)
		layoutWebView(hwnd)
	}
	invalidateAll(hwnd)
}

func stopServerAndReset(hwnd uintptr) {
	server.Stop()
	if webHostHwnd != 0 {
		procDestroyWindow.Call(webHostHwnd)
		webHostHwnd = 0
	}
	webView = nil
	webMode = false
	showingLog = false
	if consoleHwnd != 0 {
		procDestroyWindow.Call(consoleHwnd)
		consoleHwnd = 0
	}
	consoleMode = false
	urlMu.Lock()
	currentURL = "localhost:8080"
	urlMu.Unlock()
	invalidateAll(hwnd)
}

func showControlMenu(hwnd uintptr) {
	if webMode && webView != nil {
		if showingLog {
			// Switch back to Web UI first so the dark Ctrl+F modal is visible
			toggleConsoleView(hwnd)
		}
		webView.Eval(`if (window.__openWebUiShowCtrlModal) window.__openWebUiShowCtrlModal();`)
		return
	}
	stopServerAndReset(hwnd)
}

func startServerUI() {
	detectMu.Lock()
	res := detectResult
	detectMu.Unlock()
	if !res.Ready {
		return
	}
	consoleMode = true
	createConsole(mainHwnd)
	invalidateAll(mainHwnd)
	server.Start(res.ActivateBat, res.EnvPath, enqueueLog, func() {
		if mainHwnd != 0 {
			procPostMessageW.Call(mainHwnd, wmAppServerReady, 0, 0)
		}
	})
}

func paintWindow(hwnd uintptr) {
	var ps paintStruct
	hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	defer procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))

	var cr rect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr)))
	w := cr.right
	h := cr.bottom

	bodyRect := rect{left: 0, top: titleBarHeight, right: w, bottom: h}
	if consoleMode {
		fillSolidRect(hdc, bodyRect, theme.Terminal)
	} else {
		fillSolidRect(hdc, bodyRect, theme.Body)

		gr := buttonRect(w, h, btnSettings)
		if hoveredBtn == btnSettings {
			hBrush, _, _ := procCreateSolidBrush.Call(uintptr(theme.BtnHover))
			hPen, _, _ := procCreatePen.Call(psSolid, 1, uintptr(theme.BorderStrong))
			ob, _, _ := procSelectObject.Call(hdc, hBrush)
			op, _, _ := procSelectObject.Call(hdc, hPen)
			procRoundRect.Call(hdc, uintptr(gr.left), uintptr(gr.top), uintptr(gr.right), uintptr(gr.bottom), 8, 8)
			procSelectObject.Call(hdc, ob)
			procSelectObject.Call(hdc, op)
			procDeleteObject.Call(hBrush)
			procDeleteObject.Call(hPen)
		}
		procSetBkMode.Call(hdc, transparentBk)
		gearColor := theme.TextMuted
		if hoveredBtn == btnSettings {
			gearColor = theme.White
		}
		procSetTextColor.Call(hdc, uintptr(gearColor))
		if startFont != 0 {
			oldGF, _, _ := procSelectObject.Call(hdc, startFont)
			gearTxt, _ := syscall.UTF16PtrFromString("\u2699")
			procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(gearTxt)), ^uintptr(0), uintptr(unsafe.Pointer(&gr)), dtCenter|dtVCenter|dtSingleLine)
			procSelectObject.Call(hdc, oldGF)
		}

		detectMu.Lock()
		res := detectResult
		detectMu.Unlock()

		if settingsOpen {
			drawSettingsOverlay(hdc, w, h)
		} else if res.Ready && previewStep == 0 {
			sr := buttonRect(w, h, btnStart)
			btnColor := theme.Blue
			if pressedBtn == btnStart && hoveredBtn == btnStart {
				btnColor = theme.BluePress
			} else if hoveredBtn == btnStart {
				btnColor = theme.BlueHover
			}
			sb, _, _ := procCreateSolidBrush.Call(uintptr(btnColor))
			sp, _, _ := procCreatePen.Call(psSolid, 1, uintptr(btnColor))
			ob, _, _ := procSelectObject.Call(hdc, sb)
			op, _, _ := procSelectObject.Call(hdc, sp)
			procRoundRect.Call(hdc, uintptr(sr.left), uintptr(sr.top), uintptr(sr.right), uintptr(sr.bottom), 12, 12)
			procSelectObject.Call(hdc, ob)
			procSelectObject.Call(hdc, op)
			procDeleteObject.Call(sb)
			procDeleteObject.Call(sp)

			procSetBkMode.Call(hdc, transparentBk)
			procSetTextColor.Call(hdc, uintptr(theme.White))
			if startFont != 0 {
				oldF, _, _ := procSelectObject.Call(hdc, startFont)
				startText, _ := syscall.UTF16PtrFromString("Start")
				procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(startText)), ^uintptr(0), uintptr(unsafe.Pointer(&sr)), dtCenter|dtVCenter|dtSingleLine)
				procSelectObject.Call(hdc, oldF)
			}
		} else {
			hasConda := res.ActivateBat != "" && previewStep != 1
			if previewStep == 2 {
				hasConda = true
			}
			msgText := res.Message
			leftLabel := "Browse..."
			rightLabel := "Install Open WebUI"
			if previewStep == 2 {
				msgText = "Preview: Conda detected! Now choose a folder to set up Open WebUI."
			} else if !hasConda {
				if previewStep == 1 {
					msgText = "Preview: Conda is not installed. Install Miniconda first, then click Re-check."
				} else {
					msgText = "Conda is not installed. Please install Miniconda first, then restart the app."
				}
				leftLabel = "Download Miniconda"
				rightLabel = "Re-check"
			}
			msgRect := rect{left: bodyRect.left + 20, top: bodyRect.top, right: bodyRect.right - 20, bottom: bodyRect.bottom - 36}
			procSetBkMode.Call(hdc, transparentBk)
			procSetTextColor.Call(hdc, uintptr(theme.TextMuted))
			if titleFont != 0 {
				oldF, _, _ := procSelectObject.Call(hdc, titleFont)
				msgPtr, _ := syscall.UTF16PtrFromString(msgText)
				procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(msgPtr)), ^uintptr(0), uintptr(unsafe.Pointer(&msgRect)), dtCenter|dtVCenter|dtSingleLine)
				procSelectObject.Call(hdc, oldF)
			}
			drawSetupBtn := func(r rect, label string, primary, hovered bool) {
				bg := theme.Input
				border := theme.BorderStrong
				fg := theme.TextBright
				if primary {
					bg = theme.Blue
					border = theme.Blue
					fg = theme.White
					if hovered {
						bg = theme.BlueHover
						border = theme.BlueHover
					}
				} else if hovered {
					bg = theme.BtnHover
				}
				bb, _, _ := procCreateSolidBrush.Call(uintptr(bg))
				bp, _, _ := procCreatePen.Call(psSolid, 1, uintptr(border))
				ob, _, _ := procSelectObject.Call(hdc, bb)
				op, _, _ := procSelectObject.Call(hdc, bp)
				procRoundRect.Call(hdc, uintptr(r.left), uintptr(r.top), uintptr(r.right), uintptr(r.bottom), 10, 10)
				procSelectObject.Call(hdc, ob)
				procSelectObject.Call(hdc, op)
				procDeleteObject.Call(bb)
				procDeleteObject.Call(bp)
				procSetTextColor.Call(hdc, uintptr(fg))
				if titleFont != 0 {
					oldF, _, _ := procSelectObject.Call(hdc, titleFont)
					tPtr, _ := syscall.UTF16PtrFromString(label)
					procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(tPtr)), ^uintptr(0), uintptr(unsafe.Pointer(&r)), dtCenter|dtVCenter|dtSingleLine)
					procSelectObject.Call(hdc, oldF)
				}
			}
			drawSetupBtn(buttonRect(w, h, btnBrowse), leftLabel, false, hoveredBtn == btnBrowse)
			drawSetupBtn(buttonRect(w, h, btnInstall), rightLabel, true, hoveredBtn == btnInstall)
		}
	}

	fillSolidRect(hdc, rect{left: 0, top: 0, right: w, bottom: titleBarHeight}, theme.TitleBar)
	fillSolidRect(hdc, rect{left: 0, top: titleBarHeight - 1, right: w, bottom: titleBarHeight}, theme.Border)

	procSetBkMode.Call(hdc, transparentBk)
	procSetTextColor.Call(hdc, uintptr(theme.Text))
	if titleFont != 0 {
		oldFont, _, _ := procSelectObject.Call(hdc, titleFont)
		defer procSelectObject.Call(hdc, oldFont)
	}

	textLeft := int32(14)
	if appIcon != 0 {
		procDrawIconEx.Call(hdc, 10, (titleBarHeight-18)/2, appIcon, 18, 18, 0, 0, 3)
		textLeft = 34
	}
	title, _ := syscall.UTF16PtrFromString("OpenWebUi")
	textRect := rect{left: textLeft, top: 0, right: textLeft + 84, bottom: titleBarHeight}
	procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(title)), ^uintptr(0), uintptr(unsafe.Pointer(&textRect)), dtLeft|dtVCenter|dtSingleLine)

	// Server status indicator dot (green=running, yellow=starting, gray=stopped)
	dotColor := theme.TextMuted
	if webMode {
		dotColor = theme.Green
	} else if consoleMode {
		dotColor = theme.Yellow
	}
	db, _, _ := procCreateSolidBrush.Call(uintptr(dotColor))
	dp, _, _ := procCreatePen.Call(psSolid, 1, uintptr(dotColor))
	odb, _, _ := procSelectObject.Call(hdc, db)
	odp, _, _ := procSelectObject.Call(hdc, dp)
	dotX := textLeft + 82
	dotY := int32((titleBarHeight - 8) / 2)
	procEllipse.Call(hdc, uintptr(dotX), uintptr(dotY), uintptr(dotX+8), uintptr(dotY+8))
	procSelectObject.Call(hdc, odb)
	procSelectObject.Call(hdc, odp)
	procDeleteObject.Call(db)
	procDeleteObject.Call(dp)

	if webMode || consoleMode {
		pillW := int32(float64(w) * 0.36)
		if pillW < 180 {
			pillW = 180
		}
		if pillW > 420 {
			pillW = 420
		}
		px := (w - pillW) / 2
		py := int32((titleBarHeight - 22) / 2)
		pr := rect{left: px, top: py, right: px + pillW, bottom: py + 22}

		pb, _, _ := procCreateSolidBrush.Call(uintptr(theme.Input))
		pp, _, _ := procCreatePen.Call(psSolid, 1, uintptr(theme.BorderStrong))
		ob, _, _ := procSelectObject.Call(hdc, pb)
		op, _, _ := procSelectObject.Call(hdc, pp)
		procRoundRect.Call(hdc, uintptr(pr.left), uintptr(pr.top), uintptr(pr.right), uintptr(pr.bottom), 8, 8)
		procSelectObject.Call(hdc, ob)
		procSelectObject.Call(hdc, op)
		procDeleteObject.Call(pb)
		procDeleteObject.Call(pp)

		urlMu.Lock()
		uText := currentURL
		urlMu.Unlock()
		procSetTextColor.Call(hdc, uintptr(theme.TextMuted))
		uPtr, _ := syscall.UTF16PtrFromString(uText)
		procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(uPtr)), ^uintptr(0), uintptr(unsafe.Pointer(&pr)), dtCenter|dtVCenter|dtSingleLine)
	}

	if hoveredBtn == btnMin {
		fillSolidRect(hdc, buttonRect(w, h, btnMin), theme.BtnHover)
	}
	if hoveredBtn == btnMax {
		fillSolidRect(hdc, buttonRect(w, h, btnMax), theme.BtnHover)
	}
	if hoveredBtn == btnClose {
		fillSolidRect(hdc, buttonRect(w, h, btnClose), theme.CloseHover)
	}

	minPen, _, _ := procCreatePen.Call(psSolid, 1, uintptr(theme.Text))
	oldPen, _, _ := procSelectObject.Call(hdc, minPen)
	minR := buttonRect(w, h, btnMin)
	minCX, minCY := (minR.left+minR.right)/2, (minR.top+minR.bottom)/2
	drawLine(hdc, minCX-5, minCY+1, minCX+5, minCY+1)

	nullBrush, _, _ := procGetStockObject.Call(5)
	oldBrush, _, _ := procSelectObject.Call(hdc, nullBrush)
	maxR := buttonRect(w, h, btnMax)
	maxCX, maxCY := (maxR.left+maxR.right)/2, (maxR.top+maxR.bottom)/2
	if isMaximized(hwnd) {
		procRectangle.Call(hdc, uintptr(maxCX-5), uintptr(maxCY-2), uintptr(maxCX+3), uintptr(maxCY+6))
		drawLine(hdc, maxCX-2, maxCY-5, maxCX+5, maxCY-5)
		drawLine(hdc, maxCX+5, maxCY-5, maxCX+5, maxCY+2)
	} else {
		procRectangle.Call(hdc, uintptr(maxCX-4), uintptr(maxCY-4), uintptr(maxCX+5), uintptr(maxCY+5))
	}
	procSelectObject.Call(hdc, oldBrush)
	procSelectObject.Call(hdc, oldPen)
	procDeleteObject.Call(minPen)

	closeColor := theme.Text
	if hoveredBtn == btnClose {
		closeColor = theme.White
	}
	closePen, _, _ := procCreatePen.Call(psSolid, 1, uintptr(closeColor))
	oldPen, _, _ = procSelectObject.Call(hdc, closePen)
	closeR := buttonRect(w, h, btnClose)
	closeCX, closeCY := (closeR.left+closeR.right)/2, (closeR.top+closeR.bottom)/2
	drawLine(hdc, closeCX-5, closeCY-5, closeCX+5, closeCY+5)
	drawLine(hdc, closeCX-5, closeCY+5, closeCX+5, closeCY-5)
	procSelectObject.Call(hdc, oldPen)
	procDeleteObject.Call(closePen)
}

func wndProc(hwnd uintptr, message uint32, wParam, lParam uintptr) uintptr {
	switch message {
	case wmAppLog:
		flushLogs()
		return 0
	case wmAppServerReady:
		showWebUI(hwnd)
		return 0
	case wmAppShowMenu:
		showControlMenu(hwnd)
		return 0
	case wmAppURLChanged:
		invalidateAll(hwnd)
		return 0
	case wmAppDetectDone:
		detectMu.Lock()
		ready := detectResult.Ready
		detectMu.Unlock()
		invalidateAll(hwnd)
		if ready && config.GetSettings().AutoStart && !consoleMode && !webMode && previewStep == 0 {
			startServerUI()
		}
		return 0
	case wmAppStopServer:
		stopServerAndReset(hwnd)
		return 0
	case wmAppKillServer:
		removeTrayIcon(hwnd)
		server.Stop()
		procPostMessageW.Call(hwnd, wmClose, 1, 0)
		return 0
	case wmAppRestart:
		stopServerAndReset(hwnd)
		startServerUI()
		return 0
	case wmAppToggleLog:
		toggleConsoleView(hwnd)
		return 0
	case wmAppTray:
		switch lParam {
		case wmRButtonUp:
			showTrayMenu(hwnd)
		case wmLButtonDblClk:
			procShowWindow.Call(hwnd, swRestore)
			procSetForegroundWindow.Call(hwnd)
		}
		return 0

	case wmKeyDown:
		if wParam == vkEscape && settingsOpen {
			settingsOpen = false
			hoverSetting = -1
			invalidateAll(hwnd)
			return 0
		}
		ctrlState, _, _ := procGetKeyState.Call(vkControl)
		ctrlDown := int16(ctrlState) < 0
		if wParam == vkF && ctrlDown {
			showControlMenu(hwnd)
			return 0
		}
		if wParam == vkL && ctrlDown && !consoleMode && !webMode {
			if previewStep == 0 {
				previewStep = 1
			} else {
				previewStep = 0
			}
			invalidateAll(hwnd)
			return 0
		}
		if wParam == vkOem3 && ctrlDown {
			toggleConsoleView(hwnd)
			return 0
		}

	case wmCtlColorStatic:
		if consoleHwnd != 0 && lParam == consoleHwnd {
			procSetBkColor.Call(wParam, uintptr(theme.Terminal))
			procSetTextColor.Call(wParam, uintptr(theme.Text))
			return terminalBrush
		}

	case wmNCCalcSize:
		if wParam != 0 {
			if isMaximized(hwnd) {
				params := (*ncCalcSizeParams)(unsafe.Pointer(lParam))
				hMon, _, _ := procMonitorFromWindow.Call(hwnd, monitorDefaultToNearest)
				if hMon != 0 {
					var mi monitorInfo
					mi.cbSize = uint32(unsafe.Sizeof(mi))
					if ret, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi))); ret != 0 {
						params.rgrc[0] = mi.rcWork
					}
				}
			}
			return 0
		}

	case wmNCHitTest:
		pt := point{x: lowWord(lParam), y: highWord(lParam)}
		procScreenToClient.Call(hwnd, uintptr(unsafe.Pointer(&pt)))
		var cr rect
		procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr)))

		if !isMaximized(hwnd) {
			left := pt.x < resizeBorder
			right := pt.x >= cr.right-resizeBorder
			top := pt.y < resizeBorder
			bottom := pt.y >= cr.bottom-resizeBorder
			switch {
			case top && left:
				return htTopLeft
			case top && right:
				return htTopRight
			case bottom && left:
				return htBottomLeft
			case bottom && right:
				return htBottomRight
			case left:
				return htLeft
			case right:
				return htRight
			case top:
				return htTop
			case bottom:
				return htBottom
			}
		}

		if pt.y >= 0 && pt.y < titleBarHeight {
			if hitTestButton(cr.right, cr.bottom, pt.x, pt.y) != btnNone {
				return htClient
			}
			return htCaption
		}
		return htClient

	case wmMouseMove:
		if !trackingLeave {
			tme := trackMouseEventStruct{cbSize: uint32(unsafe.Sizeof(trackMouseEventStruct{})), dwFlags: tmeLeave, hwndTrack: hwnd}
			procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tme)))
			trackingLeave = true
		}
		var cr rect
		procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr)))
		x, y := lowWord(lParam), highWord(lParam)
		if settingsOpen && !consoleMode {
			card := settingsCardRect(cr.right, cr.bottom)
			newHover := -1
			closeR := settingsCloseRect(card)
			if x >= closeR.left && x < closeR.right && y >= closeR.top && y < closeR.bottom {
				newHover = -2
			} else {
				for i := range settingItems {
					rr := settingsRowRect(card, i)
					if x >= rr.left && x < rr.right && y >= rr.top && y < rr.bottom {
						newHover = i
						break
					}
				}
			}
			if newHover != hoverSetting {
				hoverSetting = newHover
				invalidateAll(hwnd)
			}
		}
		if btn := hitTestButton(cr.right, cr.bottom, x, y); btn != hoveredBtn {
			hoveredBtn = btn
			invalidateAll(hwnd)
		}
		return 0

	case wmMouseLeave:
		trackingLeave = false
		pressedBtn = btnNone
		if hoveredBtn != btnNone {
			hoveredBtn = btnNone
			invalidateAll(hwnd)
		}
		return 0

	case wmLButtonDown:
		var cr rect
		procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr)))
		pressedBtn = hitTestButton(cr.right, cr.bottom, lowWord(lParam), highWord(lParam))
		if pressedBtn == btnStart {
			invalidateAll(hwnd)
		}
		return 0

	case wmLButtonUp:
		var cr rect
		procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr)))
		x, y := lowWord(lParam), highWord(lParam)
		if settingsOpen && !consoleMode {
			card := settingsCardRect(cr.right, cr.bottom)
			closeR := settingsCloseRect(card)
			inCard := x >= card.left && x < card.right && y >= card.top && y < card.bottom
			if !inCard || (x >= closeR.left && x < closeR.right && y >= closeR.top && y < closeR.bottom) {
				settingsOpen = false
				hoverSetting = -1
				invalidateAll(hwnd)
				return 0
			}
			for i, item := range settingItems {
				rr := settingsRowRect(card, i)
				if x >= rr.left && x < rr.right && y >= rr.top && y < rr.bottom {
					config.UpdateSettings(item.flip)
					invalidateAll(hwnd)
					return 0
				}
			}
			return 0
		}
		btn := hitTestButton(cr.right, cr.bottom, x, y)
		prev := pressedBtn
		pressedBtn = btnNone
		if btn != btnNone && btn == prev {
			switch btn {
			case btnMin:
				procShowWindow.Call(hwnd, swMinimize)
			case btnMax:
				if isMaximized(hwnd) {
					procShowWindow.Call(hwnd, swRestore)
				} else {
					procShowWindow.Call(hwnd, swShowMaximized)
				}
			case btnClose:
				procPostMessageW.Call(hwnd, wmClose, 0, 0)
			case btnStart:
				startServerUI()
			case btnSettings:
				toggleSettingsOverlay(hwnd)
			case btnBrowse:
				detectMu.Lock()
				hasConda := (detectResult.ActivateBat != "" && previewStep != 1) || previewStep == 2
				detectMu.Unlock()
				if !hasConda {
					openExternalURL("https://docs.anaconda.com/miniconda/")
					return 0
				}
				if dir := browseFolder(hwnd, "Select your Open WebUI Conda environment folder"); dir != "" {
					config.UpdateSettings(func(s *config.AppSettings) { s.CustomEnvPath = dir })
					if previewStep == 0 {
						detectMu.Lock()
						detectResult.EnvPath = dir
						detectResult.Ready = detectResult.ActivateBat != ""
						detectMu.Unlock()
					} else {
						previewStep = 0
					}
					invalidateAll(hwnd)
				}
			case btnInstall:
				if previewStep == 1 {
					// Advance preview to step 2 (Conda detected -> setup Open WebUI)
					previewStep = 2
					invalidateAll(hwnd)
					return 0
				}
				if previewStep == 2 {
					// Exit preview back to real detected state
					previewStep = 0
					invalidateAll(hwnd)
					return 0
				}
				detectMu.Lock()
				res := detectResult
				detectMu.Unlock()
				if res.ActivateBat == "" {
					// Re-check for Conda & Open WebUI
					go func() {
						r := env.Detect()
						detectMu.Lock()
						detectResult = r
						detectMu.Unlock()
						if mainHwnd != 0 {
							procPostMessageW.Call(mainHwnd, wmAppDetectDone, 0, 0)
						}
					}()
					return 0
				}
				if dir := browseFolder(hwnd, "Choose folder to create the Open WebUI Conda environment"); dir != "" {
					consoleMode = true
					createConsole(hwnd)
					invalidateAll(hwnd)
					server.InstallEnv(res.ActivateBat, dir, enqueueLog, func(ok bool) {
						if ok {
							detectMu.Lock()
							detectResult.EnvPath = dir
							detectResult.Ready = true
							detectMu.Unlock()
							if mainHwnd != 0 {
								procPostMessageW.Call(mainHwnd, wmAppDetectDone, 0, 0)
							}
						}
					})
				}
			}
		} else if prev == btnStart {
			invalidateAll(hwnd)
		}
		return 0

	case wmEraseBkgnd:
		return 1
	case wmPaint:
		paintWindow(hwnd)
		return 0
	case wmExitSizeMove:
		if windowReady {
			saveWinState(hwnd)
		}
	case wmSize:
		if windowReady {
			if wParam == sizeMaximized || wParam == sizeRestored {
				saveWinState(hwnd)
			}
			layoutConsole(hwnd)
			layoutWebView(hwnd)
			invalidateAll(hwnd)
		}
	case wmClose:
		saveWinState(hwnd)
		if wParam == 0 && config.GetSettings().MinimizeToTray && (consoleMode || webMode) {
			procShowWindow.Call(hwnd, swHide)
			return 0
		}
		removeTrayIcon(hwnd)
		server.Stop()
	case wmDestroy:
		removeTrayIcon(hwnd)
		server.Stop()
		procPostQuitMessage.Call(0)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(message), wParam, lParam)
	return ret
}

func Run() {
	if !acquireSingleInstance() {
		return
	}
	runtime.LockOSThread()
	procSetProcessDpiAwarenessContext.Call(dpiAwarenessContextPerMonitorAwareV2)

	fontFace, _ := syscall.UTF16PtrFromString("Segoe UI")
	titleFont, _, _ = procCreateFontW.Call(uintptr(uint32(^uint32(13-1))), 0, 0, 0, fwMedium, 0, 0, 0, 0, 0, 0, 0, 0, uintptr(unsafe.Pointer(fontFace)))
	if titleFont != 0 {
		defer procDeleteObject.Call(titleFont)
	}
	startFont, _, _ = procCreateFontW.Call(uintptr(uint32(^uint32(16-1))), 0, 0, 0, fwMedium, 0, 0, 0, 0, 0, 0, 0, 0, uintptr(unsafe.Pointer(fontFace)))
	if startFont != 0 {
		defer procDeleteObject.Call(startFont)
	}
	monoFace, _ := syscall.UTF16PtrFromString("Consolas")
	consoleFont, _, _ = procCreateFontW.Call(uintptr(uint32(^uint32(14-1))), 0, 0, 0, fwNormal, 0, 0, 0, 0, 0, 0, 0, 0, uintptr(unsafe.Pointer(monoFace)))
	if consoleFont != 0 {
		defer procDeleteObject.Call(consoleFont)
	}
	terminalBrush, _, _ = procCreateSolidBrush.Call(uintptr(theme.Terminal))
	if terminalBrush != 0 {
		defer procDeleteObject.Call(terminalBrush)
	}

	className, err := syscall.UTF16PtrFromString("OpenWebUiWindowClass")
	if err != nil {
		log.Fatal(err)
	}
	windowTitle, err := syscall.UTF16PtrFromString("OpenWebUi")
	if err != nil {
		log.Fatal(err)
	}

	hInstance, _, _ = procGetModuleHandleW.Call(0)
	hCursor, _, _ := procLoadCursorW.Call(0, uintptr(idcArrow))
	appIcon, _, _ = procLoadIconW.Call(hInstance, 1)

	wc := wndClassExW{
		size:      uint32(unsafe.Sizeof(wndClassExW{})),
		wndProc:   syscall.NewCallback(wndProc),
		instance:  hInstance,
		icon:      appIcon,
		cursor:    hCursor,
		className: className,
		iconSm:    appIcon,
	}
	if atom, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
		log.Fatalf("RegisterClassExW failed: %v", err)
	}

	saved, hasSaved := config.LoadWindowState()
	if hasSaved {
		r := rect{left: saved.X, top: saved.Y, right: saved.X + saved.Width, bottom: saved.Y + saved.Height}
		if hMon, _, _ := procMonitorFromRect.Call(uintptr(unsafe.Pointer(&r)), monitorDefaultToNull); hMon == 0 {
			hasSaved = false
		}
	}

	hwnd, _, err := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(windowTitle)), wsOverlappedWindow, cwUseDefault, cwUseDefault, defaultWidth, defaultHeight, 0, 0, hInstance, 0)
	if hwnd == 0 {
		log.Fatalf("CreateWindowExW failed: %v", err)
	}
	mainHwnd = hwnd

	cornerPref := uint32(dwmwcRound)
	procDwmSetWindowAttribute.Call(hwnd, dwmwaWindowCornerPreference, uintptr(unsafe.Pointer(&cornerPref)), unsafe.Sizeof(cornerPref))

	if hasSaved {
		wp := windowPlacement{
			length:           uint32(unsafe.Sizeof(windowPlacement{})),
			showCmd:          swShowNormal,
			rcNormalPosition: rect{left: saved.X, top: saved.Y, right: saved.X + saved.Width, bottom: saved.Y + saved.Height},
		}
		if saved.Maximized {
			wp.showCmd = swShowMaximized
		}
		procSetWindowPlacement.Call(hwnd, uintptr(unsafe.Pointer(&wp)))
		if saved.Maximized {
			procShowWindow.Call(hwnd, swShowMaximized)
		} else {
			procShowWindow.Call(hwnd, swShow)
		}
	} else {
		procShowWindow.Call(hwnd, swShow)
	}

	const swpFlags = 0x0001 | 0x0002 | 0x0004 | 0x0020
	procSetWindowPos.Call(hwnd, 0, 0, 0, 0, 0, swpFlags)
	procUpdateWindow.Call(hwnd)
	windowReady = true
	config.LoadSettings()
	addTrayIcon(hwnd, appIcon)

	go func() {
		res := env.Detect()
		detectMu.Lock()
		detectResult = res
		detectMu.Unlock()
		if mainHwnd != 0 {
			procPostMessageW.Call(mainHwnd, wmAppDetectDone, 0, 0)
		}
	}()

	var m msg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		// Intercept Ctrl+F and Ctrl+` regardless of which child control (e.g. console) has focus
		if m.message == wmKeyDown {
			ctrlState, _, _ := procGetKeyState.Call(vkControl)
			if int16(ctrlState) < 0 {
				if m.wParam == vkF {
					showControlMenu(hwnd)
					continue
				}
				if m.wParam == vkOem3 {
					toggleConsoleView(hwnd)
					continue
				}
			}
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}
