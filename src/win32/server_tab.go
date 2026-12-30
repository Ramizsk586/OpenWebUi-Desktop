package win32

import (
	"fmt"
	"strings"

	"openwebui-desktop/src/router"
	"openwebui-desktop/src/theme"
)

var (
	routerMgr     *router.Manager
	routerLogScrl int32
	routerModScrl int32
	routerCopied  bool
)

func initRouterManager() {
	if routerMgr != nil {
		return
	}
	routerMgr = router.NewManager(func() {
		if localAIHwnd != 0 {
			procPostMessageW.Call(localAIHwnd, wmAppLocalAIChange, 0, 0)
		}
		notifyProviderWindows()
	})
}

func paintRouterLogs(hdc uintptr, area rect, logs []string) {
	hdrH := int32(30)
	drawTableCard(hdc, area, hdrH, theme.Terminal)
	drawTextAt(hdc, fmt.Sprintf("ROUTER LOGS  (%d)", len(logs)), rect{left: area.left + 14, top: area.top, right: area.right - 104, bottom: area.top + hdrH}, theme.TextMuted, titleFont, dtLeft|dtVCenter|dtSingleLine)
	clrR := rect{left: area.right - 90, top: area.top + 4, right: area.right - 8, bottom: area.top + hdrH - 4}
	addLocalAIButton(hdc, "rt_clear_logs", clrR, "Clear Logs", false, false, false, titleFont)
	registerHit("rt_clear_logs", clrR, func() {
		routerLogScrl = 0
		routerMgr.ClearLogs()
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
	if routerLogScrl > maxScroll {
		routerLogScrl = maxScroll
	}
	if routerLogScrl < 0 {
		routerLogScrl = 0
	}
	if len(logs) == 0 {
		drawTextAt(hdc, "No router logs yet. Start Server and open Google / ChatGPT to add accounts.", rect{left: area.left + 12, top: logTop, right: area.right - 12, bottom: logBottom}, theme.TextMuted, consoleFont, dtCenter|dtVCenter|dtSingleLine|dtEndEllipsis)
		return
	}
	startY := logTop - routerLogScrl
	if maxScroll > 0 && routerLogScrl == 0 {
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
	thumbPos := routerLogScrl
	if thumbPos == 0 && maxScroll > 0 {
		thumbPos = maxScroll
	}
	drawTableScrollbar(hdc, area.right-2, logTop, logBottom, thumbPos, maxScroll)
}

func paintServerTab(hdc uintptr, hwnd uintptr, w, h int32, snap router.Snapshot) {
	// Status strip
	stripR := rect{left: laPadX, top: laStripY, right: w - laPadX, bottom: laStripY + laStripH}
	drawRoundBox(hdc, stripR, 8, theme.Popup, theme.Border)

	stTxt := fmt.Sprintf("Endpoint: %s  •  No API key  •  %s  •  %d model(s)", snap.BaseURL, snap.Status.Label(), snap.HealthyCnt)
	stCol := theme.TextMuted
	if snap.Status == router.StatusRunning {
		stCol = theme.Green
	}

	sx := stripR.right - 8
	copyLbl := "Copy Endpoint"
	if routerCopied {
		copyLbl = "Copied!"
	}
	cpR := rect{left: sx - 104, top: stripR.top + 5, right: sx, bottom: stripR.bottom - 5}
	addLocalAIButton(hdc, "rt_copy", cpR, copyLbl, routerCopied, false, false, titleFont)
	registerHit("rt_copy", cpR, func() {
		if setClipboardText(hwnd, snap.BaseURL) {
			routerCopied = true
			invalidateLocalAI()
		}
	})
	sx -= 110

	modeLbl := "Round-Robin"
	if snap.StickyMode {
		modeLbl = "Sticky"
	}
	mdR := rect{left: sx - 96, top: stripR.top + 5, right: sx, bottom: stripR.bottom - 5}
	addLocalAIButton(hdc, "rt_mode", mdR, modeLbl, snap.StickyMode, false, false, titleFont)
	registerHit("rt_mode", mdR, func() { routerMgr.ToggleSticky() })
	sx -= 102

	// Compact port stepper (- / 20128 / +) for changing the built-in router port.
	pIncR := rect{left: sx - 24, top: stripR.top + 5, right: sx, bottom: stripR.bottom - 5}
	pValR := rect{left: sx - 78, top: stripR.top + 5, right: sx - 26, bottom: stripR.bottom - 5}
	pDecR := rect{left: sx - 104, top: stripR.top + 5, right: sx - 80, bottom: stripR.bottom - 5}
	addLocalAIButton(hdc, "rt_port_dec", pDecR, "-", false, false, false, titleFont)
	drawRoundBox(hdc, pValR, 6, theme.Input, theme.BorderStrong)
	drawTextAt(hdc, fmt.Sprintf("%d", snap.Port), pValR, theme.TextBright, titleFont, dtCenter|dtVCenter|dtSingleLine)
	addLocalAIButton(hdc, "rt_port_inc", pIncR, "+", false, false, false, titleFont)
	registerHit("rt_port_dec", pDecR, func() {
		if snap.Status == router.StatusRunning {
			routerMgr.SetStatusMsg("Stop Server first to change the port.")
			return
		}
		routerMgr.SetPort(snap.Port - 1)
	})
	registerHit("rt_port_inc", pIncR, func() {
		if snap.Status == router.StatusRunning {
			routerMgr.SetStatusMsg("Stop Server first to change the port.")
			return
		}
		routerMgr.SetPort(snap.Port + 1)
	})
	sx -= 110

	drawTextAt(hdc, stTxt, rect{left: stripR.left + 12, top: stripR.top, right: sx - 8, bottom: stripR.bottom}, stCol, titleFont, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)

	contentR := rect{left: laPadX, top: laContentTop, right: w - laPadX, bottom: h - laFooterH - 6}

	// Row 1: Two provider cards side-by-side (Google & ChatGPT)
	cardH := int32(96)
	gap := int32(12)
	cardW := (contentR.right - contentR.left - gap) / 2

	for idx, meta := range router.Providers {
		cx := contentR.left + int32(idx)*(cardW+gap)
		cr := rect{left: cx, top: contentR.top, right: cx + cardW, bottom: contentR.top + cardH}
		drawRoundBox(hdc, cr, 10, theme.Popup, theme.Border)

		totalAccts, enabledAccts, okModels := 0, 0, 0
		quotaHint := ""
		for _, a := range snap.Accounts {
			if a.Provider == meta.ID {
				totalAccts++
				if a.Enabled {
					enabledAccts++
					if quotaHint == "" && a.QuotaSummary != "" {
						quotaHint = a.QuotaSummary
					}
				}
			}
		}
		for _, ms := range snap.Models {
			if ms.Provider == meta.ID && ms.Healthy {
				okModels++
			}
		}

		accent := theme.BorderStrong
		if okModels > 0 {
			accent = theme.Green
		} else if enabledAccts > 0 {
			accent = theme.Blue
		}
		fillSolidRect(hdc, rect{left: cr.left + 1, top: cr.top + 12, right: cr.left + 4, bottom: cr.bottom - 12}, accent)

		drawStatusDot(hdc, cr.left+20, cr.top+25, 4, accent)
		drawTextAt(hdc, meta.Name, rect{left: cr.left + 30, top: cr.top + 12, right: cr.right - 16, bottom: cr.top + 38}, theme.TextBright, startFont, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
		info := fmt.Sprintf("%d account(s) (%d active)  •  %d responding model(s)", totalAccts, enabledAccts, okModels)
		if quotaHint != "" {
			info = fmt.Sprintf("%d active  •  %d model(s)  •  %s", enabledAccts, okModels, quotaHint)
		}
		infoCol := theme.TextMuted
		if okModels > 0 {
			infoCol = theme.Green
		}
		drawTextAt(hdc, info, rect{left: cr.left + 16, top: cr.top + 36, right: cr.right - 16, bottom: cr.top + 56}, infoCol, titleFont, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)

		btnR := rect{left: cr.left + 16, top: cr.top + 60, right: cr.left + 178, bottom: cr.top + 86}
		pCopy := meta.ID
		btnID := "rt_open_" + string(meta.ID)
		btnLbl := "Manage Google"
		if meta.ID == router.ProviderChatGPT {
			btnLbl = "Manage ChatGPT"
		}
		addLocalAIButton(hdc, btnID, btnR, btnLbl, false, idx == 0, false, titleFont)
		registerHit(btnID, btnR, func() { openProviderWindow(pCopy) })
	}

	// Row 2: Responding Models table (only healthy models shown!)
	modTop := contentR.top + cardH + 12
	remH := contentR.bottom - modTop
	modH := remH * 46 / 100
	if modH < 116 {
		modH = 116
	}
	modArea := rect{left: contentR.left, top: modTop, right: contentR.right, bottom: modTop + modH}
	mHdrH := int32(32)
	drawTableCard(hdc, modArea, mHdrH, theme.Popup)
	colProvLeft := modArea.right - 224
	colLatRight := modArea.right - 118

	drawTextAt(hdc, fmt.Sprintf("RESPONDING MODELS  (%d)", snap.HealthyCnt), rect{left: modArea.left + 14, top: modArea.top, right: colProvLeft - 8, bottom: modArea.top + mHdrH}, theme.TextMuted, titleFont, dtLeft|dtVCenter|dtSingleLine)
	drawTextAt(hdc, "PROVIDER", rect{left: colProvLeft, top: modArea.top, right: colProvLeft + 84, bottom: modArea.top + mHdrH}, theme.TextMuted, titleFont, dtCenter|dtVCenter|dtSingleLine)
	probeLbl := "Probe Models"
	if snap.Probing {
		probeLbl = "Probing..."
	}
	pbR := rect{left: modArea.right - 112, top: modArea.top + 4, right: modArea.right - 8, bottom: modArea.top + mHdrH - 4}
	addLocalAIButton(hdc, "rt_probe", pbR, probeLbl, false, false, false, titleFont)
	registerHit("rt_probe", pbR, func() { routerMgr.ProbeAll("") })

	var healthyList []router.ModelStatus
	for _, ms := range snap.Models {
		if ms.Healthy {
			healthyList = append(healthyList, ms)
		}
	}
	listTop := modArea.top + mHdrH + 2
	listBot := modArea.bottom - 4
	if len(healthyList) == 0 {
		empty := "No responding models yet. Add an account in Google / ChatGPT and click Probe Models."
		if snap.Probing {
			empty = "Probing upstream models for live responses..."
		}
		drawTextAt(hdc, empty, rect{left: modArea.left + 12, top: listTop, right: modArea.right - 12, bottom: listBot}, theme.TextMuted, titleFont, dtCenter|dtVCenter|dtSingleLine|dtEndEllipsis)
	} else {
		rowH := int32(28)
		maxSc := int32(len(healthyList))*rowH - (listBot - listTop)
		if maxSc < 0 {
			maxSc = 0
		}
		if routerModScrl > maxSc {
			routerModScrl = maxSc
		}
		if routerModScrl < 0 {
			routerModScrl = 0
		}
		rowRight := modArea.right - 2
		if maxSc > 0 {
			rowRight = modArea.right - 9
		}
		y := listTop - routerModScrl
		for i, ms := range healthyList {
			if y >= listTop && y+rowH <= listBot+2 {
				rr := rect{left: modArea.left + 2, top: y, right: rowRight, bottom: y + rowH}
				if i%2 == 1 {
					fillSolidRect(hdc, rr, theme.RowAlt)
				}
				drawRowDivider(hdc, modArea.left+12, rowRight-8, rr.bottom-1)
				drawStatusDot(hdc, modArea.left+18, (rr.top+rr.bottom)/2, 3, theme.Green)
				drawTextAt(hdc, ms.FullID, rect{left: modArea.left + 28, top: y, right: colProvLeft - 10, bottom: y + rowH}, theme.TextBright, consoleFont, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)

				pFg, pBg := theme.Text, theme.BadgeNeutralBg
				pLbl := strings.ToUpper(string(ms.Provider))
				if ms.Provider == router.ProviderChatGPT {
					pFg, pBg = theme.Blue, theme.BadgeBlueBg
				} else if ms.Provider == router.ProviderGoogle {
					pFg, pBg = theme.Green, theme.BadgeGreenBg
				}
				drawPill(hdc, rect{left: colProvLeft + 8, top: y + 4, right: colProvLeft + 76, bottom: y + rowH - 5}, pLbl, pFg, pBg, theme.BorderStrong)

				latTxt := fmt.Sprintf("%d ms", ms.LatencyMs)
				lFg, lBg := theme.Green, theme.BadgeGreenBg
				if ms.LatencyMs == 0 {
					latTxt = "catalog"
					lFg, lBg = theme.Blue, theme.BadgeBlueBg
				}
				drawPill(hdc, rect{left: colLatRight - 6, top: y + 4, right: rowRight - 10, bottom: y + rowH - 5}, latTxt, lFg, lBg, theme.BorderStrong)
			}
			y += rowH
		}
		drawTableScrollbar(hdc, modArea.right-2, listTop+2, listBot-2, routerModScrl, maxSc)
	}

	// Row 3: Router logs
	logsArea := rect{left: contentR.left, top: modArea.bottom + 12, right: contentR.right, bottom: contentR.bottom}
	paintRouterLogs(hdc, logsArea, snap.Logs)

	// Footer
	footR := rect{left: laPadX, top: h - laFooterH, right: w - laPadX, bottom: h}
	fillSolidRect(hdc, rect{left: laPadX, top: h - laFooterH, right: w - laPadX, bottom: h - laFooterH + 1}, theme.Border)
	drawTextAt(hdc, "Open WebUI: Connections → OpenAI → paste Endpoint, leave API Key empty", rect{left: footR.left, top: footR.top, right: footR.left + 480, bottom: footR.bottom}, theme.TextMuted, titleFont, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
	if snap.StatusMsg != "" {
		msgCol := theme.Text
		switch {
		case strings.HasPrefix(snap.StatusMsg, "Server error"):
			msgCol = theme.Red
		case strings.HasPrefix(snap.StatusMsg, "Probing"):
			msgCol = theme.Yellow
		case strings.HasPrefix(snap.StatusMsg, "Listening on"), strings.HasPrefix(snap.StatusMsg, "Probe complete"), strings.HasPrefix(snap.StatusMsg, "Connected"):
			msgCol = theme.Green
		}
		drawTextAt(hdc, snap.StatusMsg, rect{left: footR.left + 492, top: footR.top, right: footR.right, bottom: footR.bottom}, msgCol, titleFont, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
	}
}
