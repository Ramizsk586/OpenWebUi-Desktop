package win32

import (
	"fmt"
	"syscall"
	"unsafe"

	"openwebui-desktop/src/ngrok"
	"openwebui-desktop/src/theme"
)

var (
	ngrokTokenEditHwnd uintptr
	ngrokTokenHint     = "Paste your ngrok authtoken here..."
)

func ensureNgrokTokenEdit(hwnd uintptr, r rect) {
	if ngrokTokenEditHwnd == 0 {
		editClass, _ := syscall.UTF16PtrFromString("EDIT")
		ngrokTokenEditHwnd, _, _ = procCreateWindowExW.Call(
			0,
			uintptr(unsafe.Pointer(editClass)),
			0,
			wsChild|wsVisible|esAutoHScroll|esPassword,
			uintptr(r.left),
			uintptr(r.top),
			uintptr(r.right-r.left),
			uintptr(r.bottom-r.top),
			hwnd,
			0,
			hInstance,
			0,
		)
		if ngrokTokenEditHwnd != 0 {
			if consoleFont != 0 {
				procSendMessageW.Call(ngrokTokenEditHwnd, wmSetFont, consoleFont, 1)
			}
			// Cue banner placeholder text (EM_SETCUEBANNER = 0x1501)
			if hintPtr, err := syscall.UTF16PtrFromString(ngrokTokenHint); err == nil {
				procSendMessageW.Call(ngrokTokenEditHwnd, 0x1501, 1, uintptr(unsafe.Pointer(hintPtr)))
			}
		}
		return
	}
	procMoveWindow.Call(ngrokTokenEditHwnd, uintptr(r.left), uintptr(r.top), uintptr(r.right-r.left), uintptr(r.bottom-r.top), 1)
	procShowWindow.Call(ngrokTokenEditHwnd, swShow)
}

func hideNgrokTokenEdit() {
	if ngrokTokenEditHwnd != 0 {
		procShowWindow.Call(ngrokTokenEditHwnd, swHide)
	}
}

func readNgrokTokenInput() string {
	if ngrokTokenEditHwnd == 0 {
		return ""
	}
	var buf [512]uint16
	n, _, _ := procGetWindowTextW.Call(ngrokTokenEditHwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

func clearNgrokTokenInput() {
	if ngrokTokenEditHwnd != 0 {
		empty, _ := syscall.UTF16PtrFromString("")
		procSetWindowTextW.Call(ngrokTokenEditHwnd, uintptr(unsafe.Pointer(empty)))
	}
}

func paintNgrokLogs(hdc uintptr, area rect, logs []string) {
	hdrH := int32(30)
	drawTableCard(hdc, area, hdrH, theme.Terminal)
	drawTextAt(hdc, fmt.Sprintf("LOGS  (%d)", len(logs)), rect{left: area.left + 14, top: area.top, right: area.right - 110, bottom: area.top + hdrH}, theme.TextMuted, titleFont, dtLeft|dtVCenter|dtSingleLine)
	clrR := rect{left: area.right - 90, top: area.top + 4, right: area.right - 8, bottom: area.top + hdrH - 4}
	addLocalAIButton(hdc, "ng_clear_logs", clrR, "Clear Logs", false, false, false, titleFont)
	registerHit("ng_clear_logs", clrR, func() {
		ngrokLogScrl = 0
		ngrokMgr.ClearLogs()
	})

	lineH := int32(19)
	pad := int32(14)
	logTop := area.top + hdrH + 6
	logBottom := area.bottom - 8
	viewH := logBottom - logTop
	totalH := int32(len(logs)) * lineH
	maxScroll := totalH - viewH
	if maxScroll < 0 {
		maxScroll = 0
	}
	if ngrokLogScrl > maxScroll {
		ngrokLogScrl = maxScroll
	}
	if ngrokLogScrl < 0 {
		ngrokLogScrl = 0
	}
	if len(logs) == 0 {
		drawTextAt(hdc, "No ngrok logs yet.", rect{left: area.left + 12, top: logTop, right: area.right - 12, bottom: logBottom}, theme.TextMuted, consoleFont, dtCenter|dtVCenter|dtSingleLine|dtEndEllipsis)
		return
	}
	startY := logTop - ngrokLogScrl
	if maxScroll > 0 && ngrokLogScrl == 0 {
		startY = logBottom - totalH
	}
	rightPad := area.right - pad
	if maxScroll > 0 {
		rightPad = area.right - 14
	}
	for _, line := range logs {
		if startY+lineH >= logTop && startY <= logBottom {
			drawTextAt(hdc, line, rect{left: area.left + pad, top: startY, right: rightPad, bottom: startY + lineH}, lineColor(line), consoleFont, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
		}
		startY += lineH
	}
	thumbPos := ngrokLogScrl
	if thumbPos == 0 && maxScroll > 0 {
		thumbPos = maxScroll
	}
	drawTableScrollbar(hdc, area.right-2, logTop, logBottom, thumbPos, maxScroll)
}

func paintNgrokTab(hdc uintptr, hwnd uintptr, w, h int32, snap ngrok.Snapshot) {
	// Status strip
	stripR := rect{left: laPadX, top: laStripY, right: w - laPadX, bottom: laStripY + laStripH}
	drawRoundBox(hdc, stripR, 8, theme.Popup, theme.Border)

	stripTxt := "ngrok is not installed yet — install it first to unlock public sharing."
	stripCol := theme.Yellow
	if snap.Installed {
		ver := snap.Version
		if ver == "" {
			ver = "detected"
		}
		stripTxt = fmt.Sprintf("ngrok %s  •  Target: http://localhost:%d  •  Status: %s", ver, snap.TargetPort, snap.Status.Label())
		stripCol = theme.Green
		if snap.Status == ngrok.StatusStopped {
			stripCol = theme.Text
		} else if snap.Status == ngrok.StatusStarting || snap.Status == ngrok.StatusInstalling {
			stripCol = theme.Yellow
		}
	}

	sx := stripR.right - 8
	spR := rect{left: sx - 86, top: stripR.top + 5, right: sx, bottom: stripR.bottom - 5}
	addLocalAIButton(hdc, "ng_setpath", spR, "Set Path...", false, false, false, titleFont)
	registerHit("ng_setpath", spR, func() {
		if p := browseExeFile(hwnd, "Select ngrok.exe"); p != "" {
			ngrokMgr.SetExePath(p)
		}
	})
	sx -= 92

	if snap.Installed {
		upLbl := "Update ngrok"
		if snap.Status == ngrok.StatusInstalling {
			upLbl = "Updating..."
		}
		upR := rect{left: sx - 104, top: stripR.top + 5, right: sx, bottom: stripR.bottom - 5}
		addLocalAIButton(hdc, "ng_update", upR, upLbl, false, false, false, titleFont)
		registerHit("ng_update", upR, func() { ngrokMgr.UpdateNgrok() })
		sx -= 110
	}

	drawTextAt(hdc, stripTxt, rect{left: stripR.left + 12, top: stripR.top, right: sx - 6, bottom: stripR.bottom}, stripCol, titleFont, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)

	contentR := rect{left: laPadX, top: laContentTop, right: w - laPadX, bottom: h - laFooterH - 6}

	// ---- Gate: require ngrok installation before showing tunnel controls ----
	if !snap.Installed {
		hideNgrokTokenEdit()

		cardH := int32(180)
		cardR := rect{left: contentR.left, top: contentR.top, right: contentR.right, bottom: contentR.top + cardH}
		drawRoundBox(hdc, cardR, 10, theme.Popup, theme.Border)

		drawTextAt(hdc, "ngrok Required", rect{left: cardR.left, top: cardR.top + 22, right: cardR.right, bottom: cardR.top + 52}, theme.TextBright, startFont, dtCenter|dtVCenter|dtSingleLine)
		msg := "Install ngrok first, then click Re-check to continue and create a public Open WebUI link."
		if snap.Status == ngrok.StatusInstalling {
			msg = "Installing ngrok via winget... please wait."
		}
		drawTextAt(hdc, msg, rect{left: cardR.left + 20, top: cardR.top + 56, right: cardR.right - 20, bottom: cardR.top + 86}, theme.TextMuted, titleFont, dtCenter|dtVCenter|dtSingleLine)

		cx := (cardR.left + cardR.right) / 2
		by := cardR.top + 106
		bInst := rect{left: cx - 230, top: by, right: cx - 80, bottom: by + 38}
		bWeb := rect{left: cx - 70, top: by, right: cx + 80, bottom: by + 38}
		bChk := rect{left: cx + 90, top: by, right: cx + 230, bottom: by + 38}

		instLbl := "Install via winget"
		if snap.Status == ngrok.StatusInstalling {
			instLbl = "Installing..."
		}
		addLocalAIButton(hdc, "ng_install", bInst, instLbl, false, true, false, titleFont)
		addLocalAIButton(hdc, "ng_download", bWeb, "Open ngrok Guide", false, false, false, titleFont)
		addLocalAIButton(hdc, "ng_recheck", bChk, "Re-check", false, false, false, titleFont)

		registerHit("ng_install", bInst, func() { ngrokMgr.InstallViaWinget() })
		registerHit("ng_download", bWeb, func() { openExternalURL(ngrokSetupURL) })
		registerHit("ng_recheck", bChk, func() { ngrokMgr.CheckInstalled() })

		logsR := rect{left: contentR.left, top: cardR.bottom + 12, right: contentR.right, bottom: contentR.bottom}
		paintNgrokLogs(hdc, logsR, snap.Logs)
	} else {
		// ---- Unlocked Ngrok Public Link View ----
		topCard := rect{left: contentR.left, top: contentR.top, right: contentR.right, bottom: contentR.top + 224}
		drawRoundBox(hdc, topCard, 10, theme.Popup, theme.Border)

		// Row 1: Authtoken status + Get Token
		y := topCard.top + 14
		tokTxt := "Authtoken: Not configured"
		tokCol := theme.Yellow
		if snap.TokenSet {
			tokTxt = "Authtoken: Configured"
			tokCol = theme.Green
		}
		drawTextAt(hdc, tokTxt, rect{left: topCard.left + 16, top: y, right: topCard.right - 150, bottom: y + 26}, tokCol, titleFont, dtLeft|dtVCenter|dtSingleLine)
		getTokR := rect{left: topCard.right - 134, top: y, right: topCard.right - 16, bottom: y + 28}
		addLocalAIButton(hdc, "ng_gettok", getTokR, "Get Token", false, false, false, titleFont)
		registerHit("ng_gettok", getTokR, func() { openExternalURL(ngrokSetupURL) })

		// Row 2: Visible dark Token input box + Save Token button
		y += 34
		inputOuter := rect{left: topCard.left + 16, top: y, right: topCard.right - 144, bottom: y + 32}
		drawRoundBox(hdc, inputOuter, 6, theme.Terminal, theme.BorderStrong)
		editInner := rect{left: inputOuter.left + 8, top: inputOuter.top + 6, right: inputOuter.right - 8, bottom: inputOuter.bottom - 5}
		ensureNgrokTokenEdit(hwnd, editInner)

		saveTokR := rect{left: topCard.right - 134, top: y, right: topCard.right - 16, bottom: y + 32}
		addLocalAIButton(hdc, "ng_savetok", saveTokR, "Save Token", false, false, false, titleFont)
		registerHit("ng_savetok", saveTokR, func() {
			tok := readNgrokTokenInput()
			ngrokMgr.SaveAuthToken(tok)
			if tok != "" {
				clearNgrokTokenInput()
			}
		})

		fillSolidRect(hdc, rect{left: topCard.left + 14, top: y + 42, right: topCard.right - 14, bottom: y + 43}, theme.Border)

		// Row 3: Start / Stop Tunnel
		y += 54
		desc := fmt.Sprintf("Expose Open WebUI (http://localhost:%d) with a public HTTPS link anyone can open.", snap.TargetPort)
		drawTextAt(hdc, desc, rect{left: topCard.left + 16, top: y, right: topCard.right - 190, bottom: y + 36}, theme.Text, titleFont, dtLeft|dtVCenter|dtSingleLine)

		actR := rect{left: topCard.right - 176, top: y, right: topCard.right - 16, bottom: y + 36}
		if snap.Status == ngrok.StatusRunning || snap.Status == ngrok.StatusStarting {
			addLocalAIButton(hdc, "ng_stop", actR, "Stop Tunnel", false, false, true, titleFont)
			registerHit("ng_stop", actR, func() { ngrokCopied = false; ngrokMgr.StopTunnel() })
		} else {
			addLocalAIButton(hdc, "ng_start", actR, "Start Public Link", false, true, false, titleFont)
			registerHit("ng_start", actR, func() { ngrokCopied = false; ngrokMgr.StartTunnel() })
		}

		// Row 4: Public URL Box
		y += 48
		urlBox := rect{left: topCard.left + 16, top: y, right: topCard.right - 252, bottom: y + 40}
		drawRoundBox(hdc, urlBox, 8, theme.Terminal, theme.BorderStrong)
		if snap.PublicURL != "" {
			drawTextAt(hdc, snap.PublicURL, rect{left: urlBox.left + 12, top: urlBox.top, right: urlBox.right - 12, bottom: urlBox.bottom}, theme.Blue, consoleFont, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
		} else if snap.Status == ngrok.StatusStarting {
			drawTextAt(hdc, "Waiting for public HTTPS URL...", rect{left: urlBox.left + 12, top: urlBox.top, right: urlBox.right - 12, bottom: urlBox.bottom}, theme.Yellow, consoleFont, dtLeft|dtVCenter|dtSingleLine)
		} else {
			drawTextAt(hdc, "No active public link. Click Start Public Link above.", rect{left: urlBox.left + 12, top: urlBox.top, right: urlBox.right - 12, bottom: urlBox.bottom}, theme.TextMuted, titleFont, dtLeft|dtVCenter|dtSingleLine)
		}

		copyR := rect{left: topCard.right - 242, top: y, right: topCard.right - 144, bottom: y + 40}
		openR := rect{left: topCard.right - 136, top: y, right: topCard.right - 16, bottom: y + 40}
		copyLbl := "Copy Link"
		if ngrokCopied {
			copyLbl = "Copied!"
		}
		addLocalAIButton(hdc, "ng_copy", copyR, copyLbl, ngrokCopied, false, false, titleFont)
		addLocalAIButton(hdc, "ng_open", openR, "Open Browser", false, false, false, titleFont)
		if snap.PublicURL != "" {
			pub := snap.PublicURL
			registerHit("ng_copy", copyR, func() {
				if setClipboardText(hwnd, pub) {
					ngrokCopied = true
					invalidateLocalAI()
				}
			})
			registerHit("ng_open", openR, func() { openExternalURL(pub) })
		}

		logsR := rect{left: contentR.left, top: topCard.bottom + 12, right: contentR.right, bottom: contentR.bottom}
		paintNgrokLogs(hdc, logsR, snap.Logs)
	}

	// Footer
	footR := rect{left: laPadX, top: h - laFooterH, right: w - laPadX, bottom: h}
	fillSolidRect(hdc, rect{left: laPadX, top: h - laFooterH, right: w - laPadX, bottom: h - laFooterH + 1}, theme.Border)
	leftFoot := "ngrok Public Sharing"
	if snap.ExePath != "" {
		leftFoot = snap.ExePath
	}
	drawTextAt(hdc, leftFoot, rect{left: footR.left, top: footR.top, right: footR.left + 320, bottom: footR.bottom}, theme.TextMuted, titleFont, dtLeft|dtVCenter|dtSingleLine|dtPathEllipsis)
	if snap.StatusMsg != "" {
		drawTextAt(hdc, snap.StatusMsg, rect{left: footR.left + 332, top: footR.top, right: footR.right, bottom: footR.bottom}, theme.Text, titleFont, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
	}
}
