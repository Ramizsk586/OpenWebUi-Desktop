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
	showingLog    bool
	quickMenuOpen bool
	hoverQuick    = -1
)

func quickCardRect(clientW, clientH int32) rect {
	const cardW, cardH = int32(300), int32(228)
	bodyH := clientH - titleBarHeight
	cx := clientW / 2
	cy := titleBarHeight + bodyH/2
	return rect{left: cx - cardW/2, top: cy - cardH/2, right: cx + cardW/2, bottom: cy + cardH/2}
}

func quickCloseRect(card rect) rect {
	return rect{left: card.right - 38, top: card.top + 10, right: card.right - 12, bottom: card.top + 36}
}

func quickLocalBtnRect(card rect) rect {
	return rect{left: card.left + 16, top: card.top + 60, right: card.right - 16, bottom: card.top + 102}
}

func quickNgrokBtnRect(card rect) rect {
	return rect{left: card.left + 16, top: card.top + 112, right: card.right - 16, bottom: card.top + 154}
}

func quickServerBtnRect(card rect) rect {
	return rect{left: card.left + 16, top: card.top + 164, right: card.right - 16, bottom: card.top + 206}
}

func drawQuickModalOverlay(hdc uintptr, w, h int32) {
	card := quickCardRect(w, h)
	drawRoundBox(hdc, card, 12, theme.Popup, theme.BorderStrong)
	drawTextAt(hdc, "New", rect{left: card.left + 18, top: card.top + 8, right: card.right - 44, bottom: card.top + 42}, theme.TextBright, startFont, dtLeft|dtVCenter|dtSingleLine)

	cr := quickCloseRect(card)
	cCol := theme.TextMuted
	if hoverQuick == -2 {
		drawRoundBox(hdc, cr, 6, theme.BtnHover, theme.BtnHover)
		cCol = theme.White
	}
	cx, cy := (cr.left+cr.right)/2, (cr.top+cr.bottom)/2
	cp, _, _ := procCreatePen.Call(psSolid, 1, uintptr(cCol))
	op, _, _ := procSelectObject.Call(hdc, cp)
	drawLine(hdc, cx-4, cy-4, cx+4, cy+4)
	drawLine(hdc, cx-4, cy+4, cx+4, cy-4)
	procSelectObject.Call(hdc, op)
	procDeleteObject.Call(cp)

	fillSolidRect(hdc, rect{left: card.left + 12, top: card.top + 46, right: card.right - 12, bottom: card.top + 47}, theme.Border)

	br := quickLocalBtnRect(card)
	bg := theme.Blue
	if hoverQuick == 0 {
		bg = theme.BlueHover
	}
	drawRoundBox(hdc, br, 8, bg, bg)
	drawTextAt(hdc, "Local Models", br, theme.White, titleFont, dtCenter|dtVCenter|dtSingleLine)

	nr := quickNgrokBtnRect(card)
	nbg := theme.Input
	if hoverQuick == 1 {
		nbg = theme.BtnHover
	}
	drawRoundBox(hdc, nr, 8, nbg, theme.BorderStrong)
	drawTextAt(hdc, "Ngrok (Public Link)", nr, theme.TextBright, titleFont, dtCenter|dtVCenter|dtSingleLine)

	sr := quickServerBtnRect(card)
	sbg := theme.Input
	if hoverQuick == 2 {
		sbg = theme.BtnHover
	}
	drawRoundBox(hdc, sr, 8, sbg, theme.BorderStrong)
	drawTextAt(hdc, "Server (API Router)", sr, theme.TextBright, titleFont, dtCenter|dtVCenter|dtSingleLine)
}

func showQuickMenu(hwnd uintptr) {
	if toolsPopupOpen {
		closeToolsPopups(hwnd)
	}
	if webMode && webView != nil && !showingLog {
		webView.Eval(`if (window.__openWebUiShowQuickModal) window.__openWebUiShowQuickModal();`)
		return
	}
	if consoleMode && consoleHwnd != 0 {
		quickMenuOpen = !quickMenuOpen
		hoverQuick = -1
		if quickMenuOpen {
			procShowWindow.Call(consoleHwnd, swHide)
		} else {
			procShowWindow.Call(consoleHwnd, swShow)
		}
		invalidateAll(hwnd)
		return
	}
	settingsOpen = false
	hoverSetting = -1
	quickMenuOpen = !quickMenuOpen
	hoverQuick = -1
	invalidateAll(hwnd)
}

func closeQuickMenu(hwnd uintptr) {
	if !quickMenuOpen {
		return
	}
	quickMenuOpen = false
	hoverQuick = -1
	if consoleMode && consoleHwnd != 0 && (!webMode || showingLog) {
		procShowWindow.Call(consoleHwnd, swShow)
	}
	invalidateAll(hwnd)
}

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
	maximized := wp.showCmd == swShowMaximized ||
		(wp.showCmd == swShowMinimized && (wp.flags&wpfRestoreToMaximized) != 0)
	config.SaveWindowState(config.WindowState{
		X:         wp.rcNormalPosition.left,
		Y:         wp.rcNormalPosition.top,
		Width:     wp.rcNormalPosition.right - wp.rcNormalPosition.left,
		Height:    wp.rcNormalPosition.bottom - wp.rcNormalPosition.top,
		Maximized: maximized,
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
		ready := detectResult.Ready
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
		procSetWindowPos.Call(consoleHwnd, 0, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
		layoutConsole(hwnd)
		procSendMessageW.Call(consoleHwnd, emScrollCaret, 0, 0)
		procInvalidateRect.Call(consoleHwnd, 0, 1)
	} else {
		procShowWindow.Call(consoleHwnd, swHide)
		procShowWindow.Call(webHostHwnd, swShow)
		procSetWindowPos.Call(webHostHwnd, 0, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
		layoutWebView(hwnd)
	}
	invalidateAll(hwnd)
}

func stopServerAndReset(hwnd uintptr) {
	server.Stop()
	clearPendingLogs()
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
	hoveredBtn = btnNone
	pressedBtn = btnNone
	urlMu.Lock()
	currentURL = formatDisplayURL(server.URL())
	urlMu.Unlock()
	invalidateAll(hwnd)
}

func showControlMenu(hwnd uintptr) {
	if toolsPopupOpen {
		closeToolsPopups(hwnd)
	}
	if webMode && webView != nil {
		if showingLog {
			// Switch back to Web UI first so the dark Ctrl+F modal is visible
			toggleConsoleView(hwnd)
		}
		webView.Eval(`if (window.__openWebUiShowCtrlModal) window.__openWebUiShowCtrlModal();`)
		return
	}
	if consoleMode {
		stopServerAndReset(hwnd)
	}
}

func startServerUI() {
	detectMu.Lock()
	res := detectResult
	detectMu.Unlock()
	if !res.Ready {
		return
	}
	settingsOpen = false
	hoverSetting = -1
	hoveredBtn = btnNone
	pressedBtn = btnNone
	consoleMode = true
	clearPendingLogs()
	urlMu.Lock()
	currentURL = formatDisplayURL(server.URL())
	urlMu.Unlock()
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
	screenHDC, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	defer procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))

	var cr rect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr)))
	w := cr.right
	h := cr.bottom
	if w <= 0 || h <= 0 {
		return
	}

	// Double-buffer into an off-screen DC to eliminate hover/resize flicker.
	hdc := screenHDC
	memDC, _, _ := procCreateCompatibleDC.Call(screenHDC)
	var memBmp, oldBmp uintptr
	if memDC != 0 {
		memBmp, _, _ = procCreateCompatibleBitmap.Call(screenHDC, uintptr(w), uintptr(h))
		if memBmp != 0 {
			oldBmp, _, _ = procSelectObject.Call(memDC, memBmp)
			hdc = memDC
			defer func() {
				procBitBlt.Call(screenHDC, 0, 0, uintptr(w), uintptr(h), memDC, 0, 0, srccopy)
				procSelectObject.Call(memDC, oldBmp)
				procDeleteObject.Call(memBmp)
				procDeleteDC.Call(memDC)
			}()
		} else {
			procDeleteDC.Call(memDC)
		}
	}

	bodyRect := rect{left: 0, top: titleBarHeight, right: w, bottom: h}
	if toolsPopupOpen {
		fillSolidRect(hdc, bodyRect, theme.RGB(20, 20, 17))
	} else if quickMenuOpen && consoleMode {
		fillSolidRect(hdc, bodyRect, theme.Terminal)
		drawQuickModalOverlay(hdc, w, h)
	} else if consoleMode {
		fillSolidRect(hdc, bodyRect, theme.Terminal)
	} else {
		fillSolidRect(hdc, bodyRect, theme.Body)

		gr := buttonRect(w, h, btnSettings)
		if hoveredBtn == btnSettings {
			drawRoundBox(hdc, gr, 8, theme.BtnHover, theme.BorderStrong)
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

		if quickMenuOpen {
			drawQuickModalOverlay(hdc, w, h)
		} else if settingsOpen {
			drawSettingsOverlay(hdc, w, h)
		} else if res.Ready {
			sr := buttonRect(w, h, btnStart)
			btnColor := theme.Blue
			if pressedBtn == btnStart && hoveredBtn == btnStart {
				btnColor = theme.BluePress
			} else if hoveredBtn == btnStart {
				btnColor = theme.BlueHover
			}
			drawRoundBox(hdc, sr, 12, btnColor, btnColor)

			procSetBkMode.Call(hdc, transparentBk)
			procSetTextColor.Call(hdc, uintptr(theme.White))
			if startFont != 0 {
				oldF, _, _ := procSelectObject.Call(hdc, startFont)
				startText, _ := syscall.UTF16PtrFromString("Start")
				procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(startText)), ^uintptr(0), uintptr(unsafe.Pointer(&sr)), dtCenter|dtVCenter|dtSingleLine)
				procSelectObject.Call(hdc, oldF)
			}
		} else {
			hasConda := res.ActivateBat != ""
			msgText := res.Message
			leftLabel := "Browse..."
			rightLabel := "Install Open WebUI"
			if !hasConda {
				msgText = "Conda is not installed. Please install Miniconda first, then restart the app."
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
				bg, border, fg := theme.Input, theme.BorderStrong, theme.TextBright
				if primary {
					bg, border, fg = theme.Blue, theme.Blue, theme.White
					if hovered {
						bg, border = theme.BlueHover, theme.BlueHover
					}
				} else if hovered {
					bg = theme.BtnHover
				}
				drawRoundBox(hdc, r, 10, bg, border)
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
	var oldFont uintptr
	if titleFont != 0 {
		oldFont, _, _ = procSelectObject.Call(hdc, titleFont)
	}

	textLeft := int32(14)
	if appIcon != 0 {
		procDrawIconEx.Call(hdc, 10, (titleBarHeight-18)/2, appIcon, 18, 18, 0, 0, 3)
		textLeft = 34
	}
	title, _ := syscall.UTF16PtrFromString("OpenWebUi")
	measureRect := rect{left: textLeft, top: 0, right: textLeft + 160, bottom: titleBarHeight}
	procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(title)), ^uintptr(0), uintptr(unsafe.Pointer(&measureRect)), dtLeft|dtVCenter|dtSingleLine|dtCalcRect)
	textRect := rect{left: textLeft, top: 0, right: measureRect.right + 2, bottom: titleBarHeight}
	procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(title)), ^uintptr(0), uintptr(unsafe.Pointer(&textRect)), dtLeft|dtVCenter|dtSingleLine)

	// Server status indicator dot placed dynamically after the title text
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
	dotX := textRect.right + 8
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

		drawRoundBox(hdc, pr, 8, theme.Input, theme.BorderStrong)

		urlMu.Lock()
		uText := currentURL
		urlMu.Unlock()
		procSetTextColor.Call(hdc, uintptr(theme.TextMuted))
		uPtr, _ := syscall.UTF16PtrFromString(uText)
		procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(uPtr)), ^uintptr(0), uintptr(unsafe.Pointer(&pr)), dtCenter|dtVCenter|dtSingleLine)
	}

	if titleFont != 0 {
		procSelectObject.Call(hdc, oldFont)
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
		if ready && config.GetSettings().AutoStart && !consoleMode && !webMode {
			startServerUI()
		}
		return 0
	case wmAppStopServer:
		stopServerAndReset(hwnd)
		return 0
	case wmAppKillServer:
		removeTrayIcon(hwnd)
		shutdownLocalAI()
		server.Stop()
		procPostMessageW.Call(hwnd, wmClose, 1, 0)
		return 0
	case wmAppQuickMenu:
		showQuickMenu(hwnd)
		return 0
	case wmAppOpenLocalAI:
		quickMenuOpen = false
		hoverQuick = -1
		openLocalModelsWindow()
		return 0
	case wmAppOpenNgrok:
		quickMenuOpen = false
		hoverQuick = -1
		openNgrokWindow()
		return 0
	case wmAppOpenServer:
		quickMenuOpen = false
		hoverQuick = -1
		openServerWindow()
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
		if wParam == vkEscape {
			if activeProvPopup != "" {
				backToServerTab()
				return 0
			}
			if toolsPopupOpen {
				closeToolsPopups(hwnd)
				return 0
			}
			if quickMenuOpen {
				closeQuickMenu(hwnd)
				return 0
			}
			if settingsOpen {
				settingsOpen = false
				hoverSetting = -1
				invalidateAll(hwnd)
				return 0
			}
		}
		ctrlState, _, _ := procGetKeyState.Call(vkControl)
		ctrlDown := int16(ctrlState) < 0
		if wParam == vkF && ctrlDown {
			showControlMenu(hwnd)
			return 0
		}
		if wParam == vkN && ctrlDown {
			showQuickMenu(hwnd)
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
		if quickMenuOpen {
			card := quickCardRect(cr.right, cr.bottom)
			nh := -1
			if inRect(quickCloseRect(card), x, y) {
				nh = -2
			} else if inRect(quickLocalBtnRect(card), x, y) {
				nh = 0
			} else if inRect(quickNgrokBtnRect(card), x, y) {
				nh = 1
			} else if inRect(quickServerBtnRect(card), x, y) {
				nh = 2
			}
			if nh != hoverQuick {
				hoverQuick = nh
				invalidateAll(hwnd)
			}
			if y < titleBarHeight {
				if btn := hitTestButton(cr.right, cr.bottom, x, y); btn != hoveredBtn {
					hoveredBtn = btn
					invalidateAll(hwnd)
				}
			}
			return 0
		}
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

	case wmGetMinMaxInfo:
		mmi := (*minMaxInfo)(unsafe.Pointer(lParam))
		mmi.ptMinTrackSize.x = minTrackWidth
		mmi.ptMinTrackSize.y = minTrackHeight
		return 0

	case wmMouseLeave:
		trackingLeave = false
		pressedBtn = btnNone
		changed := hoveredBtn != btnNone || hoverSetting != -1 || hoverQuick != -1
		hoveredBtn = btnNone
		hoverSetting = -1
		hoverQuick = -1
		if changed {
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
		if toolsPopupOpen && y >= titleBarHeight {
			// Clicking on the dimmed backdrop outside the centered modal card closes it.
			closeToolsPopups(hwnd)
			return 0
		}
		if quickMenuOpen && y >= titleBarHeight {
			card := quickCardRect(cr.right, cr.bottom)
			if inRect(quickLocalBtnRect(card), x, y) {
				quickMenuOpen = false
				hoverQuick = -1
				openLocalModelsWindow()
				return 0
			}
			if inRect(quickNgrokBtnRect(card), x, y) {
				quickMenuOpen = false
				hoverQuick = -1
				openNgrokWindow()
				return 0
			}
			if inRect(quickServerBtnRect(card), x, y) {
				quickMenuOpen = false
				hoverQuick = -1
				openServerWindow()
				return 0
			}
			if !inRect(card, x, y) || inRect(quickCloseRect(card), x, y) {
				closeQuickMenu(hwnd)
				return 0
			}
			return 0
		}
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
				hasConda := detectResult.ActivateBat != ""
				detectMu.Unlock()
				if !hasConda {
					openExternalURL("https://docs.anaconda.com/miniconda/")
					return 0
				}
				if dir := browseFolder(hwnd, "Select your Open WebUI Conda environment folder"); dir != "" {
					resolved := env.ResolveOpenWebUIEnv(dir)
					if resolved != "" {
						config.UpdateSettings(func(s *config.AppSettings) { s.CustomEnvPath = resolved })
						detectMu.Lock()
						detectResult.EnvPath = resolved
						detectResult.Ready = detectResult.ActivateBat != ""
						detectResult.Message = ""
						detectMu.Unlock()
					} else {
						detectMu.Lock()
						detectResult.Message = "open-webui.exe was not found in that folder's Scripts directory."
						detectMu.Unlock()
					}
					invalidateAll(hwnd)
				}
			case btnInstall:
				detectMu.Lock()
				res := detectResult
				detectMu.Unlock()
				if res.ActivateBat == "" {
					// Re-check for Conda & Open WebUI
					go func() {
						r := env.Detect(config.GetSettings().CustomEnvPath)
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
					hoveredBtn = btnNone
					pressedBtn = btnNone
					clearPendingLogs()
					createConsole(hwnd)
					invalidateAll(hwnd)
					server.InstallEnv(res.ActivateBat, dir, enqueueLog, func(ok bool) {
						if ok {
							config.UpdateSettings(func(s *config.AppSettings) { s.CustomEnvPath = dir })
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
			layoutToolsPopups(hwnd)
			invalidateAll(hwnd)
		}
	case wmClose:
		saveWinState(hwnd)
		if wParam == 0 && config.GetSettings().MinimizeToTray && (consoleMode || webMode) {
			procShowWindow.Call(hwnd, swHide)
			return 0
		}
		removeTrayIcon(hwnd)
		shutdownLocalAI()
		server.Stop()
	case wmDestroy:
		removeTrayIcon(hwnd)
		shutdownLocalAI()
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
		res := env.Detect(config.GetSettings().CustomEnvPath)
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
		// Intercept Esc / Ctrl+N / Ctrl+F / Ctrl+` regardless of which child control has focus
		if m.message == wmKeyDown {
			if m.wParam == vkEscape && toolsPopupOpen {
				if activeProvPopup != "" {
					backToServerTab()
				} else if localAIView == laViewModel {
					localAIView = laViewModels
					localAIConfigM = nil
					invalidateLocalAI()
				} else {
					closeToolsPopups(hwnd)
				}
				continue
			}
			ctrlState, _, _ := procGetKeyState.Call(vkControl)
			if int16(ctrlState) < 0 {
				if m.wParam == vkN {
					showQuickMenu(hwnd)
					continue
				}
				if !toolsPopupOpen {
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
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}
