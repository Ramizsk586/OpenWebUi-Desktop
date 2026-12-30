package win32

import (
	"fmt"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"openwebui-desktop/src/router"
	"openwebui-desktop/src/theme"
)

const (
	wmAppProvChange = wmApp + 18
	provWinClass    = "OpenWebUiProviderWindowClass"
	provWinW        = 780
	provWinH        = 580
	provMinW        = 680
	provMinH        = 480
)

type providerWinState struct {
	provider      router.ProviderID
	hwnd          uintptr
	oauthMode     bool
	editingOAuth  bool
	labelEdit     uintptr
	keyEdit       uintptr
	clientIDEdit  uintptr
	clientSecEdit uintptr
	oauthLoaded   bool
	localErr      string
	hits          []hitBox
	hoverID       string
	tracking      bool
	acctScroll    int32
	modScroll     int32
}

var (
	provWinReg  bool
	provWndProc uintptr
	provWindows = map[router.ProviderID]*providerWinState{}
)

func notifyProviderWindows() {
	for _, pw := range provWindows {
		if pw.hwnd != 0 {
			procPostMessageW.Call(pw.hwnd, wmAppProvChange, 0, 0)
		}
	}
}

func openProviderWindow(pid router.ProviderID) {
	initRouterManager()
	meta, ok := router.MetaFor(pid)
	if !ok {
		return
	}
	toolsPopupOpen = true
	activeProvPopup = pid
	hideNgrokTokenEdit()
	if localAIHwnd != 0 {
		procShowWindow.Call(localAIHwnd, swHide)
	}
	for p, other := range provWindows {
		if p != pid && other.hwnd != 0 {
			procShowWindow.Call(other.hwnd, swHide)
		}
	}
	syncMainBackgroundForModal(true)

	if pw, exists := provWindows[pid]; exists && pw.hwnd != 0 {
		layoutToolsPopups(mainHwnd)
		procShowWindow.Call(pw.hwnd, swShow)
		procInvalidateRect.Call(pw.hwnd, 0, 0)
		return
	}

	className, _ := syscall.UTF16PtrFromString(provWinClass)
	if !provWinReg {
		provWndProc = syscall.NewCallback(providerWndProc)
		wc := wndClassExW{
			size:      uint32(unsafe.Sizeof(wndClassExW{})),
			wndProc:   provWndProc,
			instance:  hInstance,
			icon:      appIcon,
			cursor:    mustArrowCursor(),
			className: className,
			iconSm:    appIcon,
		}
		if atom, _, _ := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
			backToServerTab()
			return
		}
		provWinReg = true
	}

	mr := calcModalRect(mainHwnd, provWinW, provWinH)
	mw, mh := mr.right-mr.left, mr.bottom-mr.top
	title, _ := syscall.UTF16PtrFromString(meta.Name + " — Multi-Account")
	const wsClipChildren = 0x02000000
	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(title)),
		wsChild|wsVisible|wsClipChildren,
		uintptr(mr.left), uintptr(mr.top),
		uintptr(mw), uintptr(mh),
		mainHwnd, 0,
		hInstance, 0,
	)
	if hwnd == 0 {
		backToServerTab()
		return
	}

	pw := &providerWinState{provider: pid, hwnd: hwnd}
	provWindows[pid] = pw
	applyRoundedModalRegion(hwnd, mw, mh)
	procUpdateWindow.Call(hwnd)
}

func findProviderWin(hwnd uintptr) *providerWinState {
	for _, pw := range provWindows {
		if pw.hwnd == hwnd {
			return pw
		}
	}
	return nil
}

func ensureProvEdit(hwnd uintptr, target *uintptr, r rect, password bool, hint string) {
	if *target == 0 {
		editClass, _ := syscall.UTF16PtrFromString("EDIT")
		style := uintptr(wsChild | wsVisible | esAutoHScroll)
		if password {
			style |= esPassword
		}
		*target, _, _ = procCreateWindowExW.Call(
			0,
			uintptr(unsafe.Pointer(editClass)),
			0,
			style,
			uintptr(r.left), uintptr(r.top),
			uintptr(r.right-r.left), uintptr(r.bottom-r.top),
			hwnd, 0, hInstance, 0,
		)
		if *target != 0 {
			if consoleFont != 0 {
				procSendMessageW.Call(*target, wmSetFont, consoleFont, 1)
			}
			if hintPtr, err := syscall.UTF16PtrFromString(hint); err == nil {
				procSendMessageW.Call(*target, 0x1501, 1, uintptr(unsafe.Pointer(hintPtr)))
			}
		}
		return
	}
	procMoveWindow.Call(*target, uintptr(r.left), uintptr(r.top), uintptr(r.right-r.left), uintptr(r.bottom-r.top), 1)
}

func readEditStr(edit uintptr) string {
	if edit == 0 {
		return ""
	}
	var buf [4096]uint16
	n, _, _ := procGetWindowTextW.Call(edit, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

func setEditStr(edit uintptr, val string) {
	if edit == 0 {
		return
	}
	ptr, _ := syscall.UTF16PtrFromString(val)
	procSetWindowTextW.Call(edit, uintptr(unsafe.Pointer(ptr)))
}

func showOrHideEdit(edit uintptr, show bool) {
	if edit == 0 {
		return
	}
	if show {
		procShowWindow.Call(edit, swShow)
	} else {
		procShowWindow.Call(edit, swHide)
	}
}

func clearEditStr(edit uintptr) {
	setEditStr(edit, "")
}

func paintProviderWin(pw *providerWinState) {
	hwnd := pw.hwnd
	meta, _ := router.MetaFor(pw.provider)
	snap := routerMgr.Snapshot()

	var ps paintStruct
	screenHDC, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	defer procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))

	var cr rect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr)))
	w, h := cr.right, cr.bottom
	if w <= 0 || h <= 0 {
		return
	}

	hdc := screenHDC
	memDC, _, _ := procCreateCompatibleDC.Call(screenHDC)
	if memDC != 0 {
		if memBmp, _, _ := procCreateCompatibleBitmap.Call(screenHDC, uintptr(w), uintptr(h)); memBmp != 0 {
			oldBmp, _, _ := procSelectObject.Call(memDC, memBmp)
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

	defer func() {
		drawModalBorder(hdc, w, h)
	}()

	pw.hits = pw.hits[:0]
	addBtn := func(id string, r rect, label string, active, primary, danger bool, fn func()) {
		bg, border, fg := theme.Input, theme.BorderStrong, theme.Text
		hovered := pw.hoverID == id
		switch {
		case danger:
			bg, border, fg = theme.RGB(86, 48, 44), theme.RGB(140, 62, 54), theme.TextBright
			if hovered {
				bg, border, fg = theme.CloseHover, theme.CloseHover, theme.White
			}
		case primary:
			bg, border, fg = theme.Blue, theme.Blue, theme.White
			if hovered {
				bg, border = theme.BlueHover, theme.BlueHover
			}
		case active:
			bg, border, fg = theme.RGB(52, 52, 46), theme.Blue, theme.TextBright
		case hovered:
			bg, fg = theme.BtnHover, theme.TextBright
		}
		drawRoundBox(hdc, r, 7, bg, border)
		drawTextAt(hdc, label, r, fg, titleFont, dtCenter|dtVCenter|dtSingleLine)
		pw.hits = append(pw.hits, hitBox{id: id, r: r, onClick: fn})
	}

	fillSolidRect(hdc, rect{left: 0, top: titleBarHeight, right: w, bottom: h}, theme.Body)
	fillSolidRect(hdc, rect{left: 0, top: 0, right: w, bottom: titleBarHeight}, theme.TitleBar)
	fillSolidRect(hdc, rect{left: 0, top: titleBarHeight - 1, right: w, bottom: titleBarHeight}, theme.Border)

	backR := rect{left: 8, top: 5, right: 72, bottom: titleBarHeight - 5}
	addBtn("cap_back", backR, "← Back", false, false, false, func() { backToServerTab() })
	drawTextAt(hdc, meta.Name+" — Multi-Account", rect{left: 82, top: 0, right: w - 44, bottom: titleBarHeight}, theme.TextBright, titleFont, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)

	// Modal close button (×) — matches Ctrl+N / Settings popup style
	bCls := rect{left: w - 36, top: 4, right: w - 8, bottom: titleBarHeight - 4}
	cCol := theme.TextMuted
	if pw.hoverID == "cap_close" {
		drawRoundBox(hdc, bCls, 6, theme.BtnHover, theme.BtnHover)
		cCol = theme.White
	}
	cp, _, _ := procCreatePen.Call(psSolid, 1, uintptr(cCol))
	op, _, _ := procSelectObject.Call(hdc, cp)
	ccx, ccy := (bCls.left+bCls.right)/2, (bCls.top+bCls.bottom)/2
	drawLine(hdc, ccx-4, ccy-4, ccx+4, ccy+4)
	drawLine(hdc, ccx-4, ccy+4, ccx+4, ccy-4)
	procSelectObject.Call(hdc, op)
	procDeleteObject.Call(cp)
	pw.hits = append(pw.hits,
		hitBox{id: "cap_close", r: bCls, onClick: func() { closeToolsPopups(mainHwnd) }},
	)

	// ---- Add Account Card (API Key | Provider-Specific Sign-In) ----
	pad := int32(16)
	isChatGPT := pw.provider == router.ProviderChatGPT
	appCfg := routerMgr.GetOAuthAppConfig(pw.provider)
	hasOAuthClient := appCfg.ClientID != ""
	needsSecret := pw.provider == router.ProviderGoogle && appCfg.ClientSecret == ""
	showOAuthInputs := !isChatGPT && pw.oauthMode && (!hasOAuthClient || needsSecret || pw.editingOAuth)

	cardH := int32(118)
	if pw.oauthMode {
		if isChatGPT {
			cardH = 124
		} else if showOAuthInputs {
			cardH = 148
		} else {
			cardH = 114
		}
	}
	addCard := rect{left: pad, top: titleBarHeight + 12, right: w - pad, bottom: titleBarHeight + 12 + cardH}
	drawRoundBox(hdc, addCard, 10, theme.Popup, theme.Border)

	// Mode toggle buttons: API Key | OAuth Sign-In (Google) / Sign in with ChatGPT (ChatGPT)
	addBtn("pv_mode_key", rect{left: addCard.left + 14, top: addCard.top + 8, right: addCard.left + 104, bottom: addCard.top + 34}, "API Key", !pw.oauthMode, false, false, func() {
		pw.oauthMode = false
		pw.localErr = ""
		procInvalidateRect.Call(hwnd, 0, 0)
	})
	authModeLbl := "OAuth Sign-In"
	authModeRight := addCard.left + 228
	if isChatGPT {
		authModeLbl = "Sign in with ChatGPT"
		authModeRight = addCard.left + 276
	}
	addBtn("pv_mode_oauth", rect{left: addCard.left + 112, top: addCard.top + 8, right: authModeRight, bottom: addCard.top + 34}, authModeLbl, pw.oauthMode, false, false, func() {
		pw.oauthMode = true
		pw.localErr = ""
		procInvalidateRect.Call(hwnd, 0, 0)
	})

	hasOurOAuth := snap.OAuthProvider == "" || snap.OAuthProvider == pw.provider
	oauthStatusColor := func(status string) uint32 {
		switch {
		case snap.OAuthPending:
			return theme.Yellow
		case strings.HasPrefix(status, "Connected (plan usage"):
			return theme.Yellow
		case strings.HasPrefix(status, "Connected"):
			return theme.Green
		case strings.HasPrefix(status, "OAuth error"):
			return theme.Red
		default:
			return theme.TextMuted
		}
	}

	if !pw.oauthMode {
		showOrHideEdit(pw.clientIDEdit, false)
		showOrHideEdit(pw.clientSecEdit, false)
		addBtn("pv_getkey", rect{left: addCard.right - 122, top: addCard.top + 8, right: addCard.right - 12, bottom: addCard.top + 34}, "Get API Key", false, false, false, func() {
			openExternalURL(meta.KeyURL)
		})

		lblY := addCard.top + 42
		drawTextAt(hdc, "Account Label", rect{left: addCard.left + 16, top: lblY, right: addCard.left + 184, bottom: lblY + 18}, theme.TextMuted, titleFont, dtLeft|dtVCenter|dtSingleLine)
		drawTextAt(hdc, "API Key", rect{left: addCard.left + 196, top: lblY, right: addCard.right - 126, bottom: lblY + 18}, theme.TextMuted, titleFont, dtLeft|dtVCenter|dtSingleLine)

		rowY := lblY + 20
		lblOuter := rect{left: addCard.left + 14, top: rowY, right: addCard.left + 184, bottom: rowY + 34}
		drawRoundBox(hdc, lblOuter, 6, theme.Terminal, theme.BorderStrong)
		ensureProvEdit(hwnd, &pw.labelEdit, rect{left: lblOuter.left + 8, top: lblOuter.top + 7, right: lblOuter.right - 8, bottom: lblOuter.bottom - 5}, false, "Personal")
		showOrHideEdit(pw.labelEdit, true)

		keyOuter := rect{left: lblOuter.right + 10, top: rowY, right: addCard.right - 126, bottom: rowY + 34}
		drawRoundBox(hdc, keyOuter, 6, theme.Terminal, theme.BorderStrong)
		ensureProvEdit(hwnd, &pw.keyEdit, rect{left: keyOuter.left + 8, top: keyOuter.top + 7, right: keyOuter.right - 8, bottom: keyOuter.bottom - 5}, true, "API key")
		showOrHideEdit(pw.keyEdit, true)

		addBtn("pv_add", rect{left: addCard.right - 116, top: rowY, right: addCard.right - 12, bottom: rowY + 34}, "Add Account", false, true, false, func() {
			label := readEditStr(pw.labelEdit)
			key := readEditStr(pw.keyEdit)
			if err := routerMgr.AddAccount(pw.provider, label, key); err == nil {
				pw.localErr = ""
				clearEditStr(pw.labelEdit)
				clearEditStr(pw.keyEdit)
				routerMgr.ProbeAll(pw.provider)
			} else {
				pw.localErr = "Paste your API key into the box first."
				routerMgr.SetStatusMsg(pw.localErr)
				procInvalidateRect.Call(hwnd, 0, 0)
			}
		})
		if pw.localErr != "" {
			drawTextAt(hdc, pw.localErr, rect{left: addCard.left + 16, top: rowY + 36, right: addCard.right - 14, bottom: addCard.bottom - 4}, theme.Red, titleFont, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
		}
	} else if isChatGPT {
		// Default Codex OAuth (ChatGPT Free/Plus/Pro/Team with 5h/weekly quota) — no Client ID or Secret needed.
		showOrHideEdit(pw.labelEdit, false)
		showOrHideEdit(pw.keyEdit, false)
		showOrHideEdit(pw.clientIDEdit, false)
		showOrHideEdit(pw.clientSecEdit, false)

		addBtn("pv_cg_siwc", rect{left: addCard.right - 96, top: addCard.top + 8, right: addCard.right - 12, bottom: addCard.top + 34}, "Use SIWC", false, false, false, func() {
			_ = routerMgr.StartChatGPTSIWC("", openExternalURL)
		})
		addBtn("pv_cg_usage", rect{left: addCard.right - 196, top: addCard.top + 8, right: addCard.right - 104, bottom: addCard.top + 34}, "Plan Usage", false, false, false, func() {
			openExternalURL(router.CodexUsageURL)
		})

		signLbl := "Sign in with ChatGPT"
		if snap.OAuthPending && hasOurOAuth {
			signLbl = "Waiting for browser..."
		}
		signR := rect{left: addCard.left + 14, top: addCard.top + 48, right: addCard.left + 216, bottom: addCard.top + 86}
		addBtn("pv_cg_signin", signR, signLbl, false, true, false, func() {
			_ = routerMgr.StartCodexOAuth("", openExternalURL)
		})
		statusLeft := signR.right + 12
		if snap.OAuthPending && hasOurOAuth {
			cancelR := rect{left: signR.right + 8, top: addCard.top + 52, right: signR.right + 82, bottom: addCard.top + 82}
			addBtn("pv_cg_cancel", cancelR, "Cancel", false, false, true, func() {
				routerMgr.CancelOAuth()
			})
			statusLeft = cancelR.right + 10
		}

		statusTxt := "Connects ChatGPT Free/Plus/Pro/Team via Codex OAuth (5h & weekly limit)."
		statusCol := theme.TextMuted
		if snap.OAuthStatus != "" && hasOurOAuth {
			statusTxt = snap.OAuthStatus
			statusCol = oauthStatusColor(snap.OAuthStatus)
		}
		drawTextAt(hdc, statusTxt, rect{left: statusLeft, top: signR.top, right: addCard.right - 14, bottom: signR.bottom}, statusCol, titleFont, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)

		metaTxt := "Codex OAuth  •  chatgpt.com/backend-api/codex/responses  •  Callback: localhost:1455"
		drawTextAt(hdc, metaTxt, rect{left: addCard.left + 16, top: addCard.top + 92, right: addCard.right - 16, bottom: addCard.bottom - 8}, theme.TextMuted, consoleFont, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
	} else if !showOAuthInputs {
		// One-click browser sign-in mode (Client ID already configured via settings or env var).
		showOrHideEdit(pw.labelEdit, false)
		showOrHideEdit(pw.keyEdit, false)
		showOrHideEdit(pw.clientIDEdit, false)
		showOrHideEdit(pw.clientSecEdit, false)

		addBtn("pv_oauth_edit", rect{left: addCard.right - 178, top: addCard.top + 8, right: addCard.right - 12, bottom: addCard.top + 34}, "Edit Client ID / Secret", false, false, false, func() {
			pw.editingOAuth = true
			pw.oauthLoaded = false
			procInvalidateRect.Call(hwnd, 0, 0)
		})

		signLbl := "Sign in with Browser"
		if snap.OAuthPending && hasOurOAuth {
			signLbl = "Waiting for browser..."
		}
		signR := rect{left: addCard.left + 14, top: addCard.top + 48, right: addCard.left + 206, bottom: addCard.top + 86}
		addBtn("pv_oauth_go", signR, signLbl, false, true, false, func() {
			_ = routerMgr.StartOAuthFlow(pw.provider, openExternalURL)
		})
		statusLeft := signR.right + 12
		if snap.OAuthPending && hasOurOAuth {
			cancelR := rect{left: signR.right + 8, top: addCard.top + 52, right: signR.right + 80, bottom: addCard.top + 82}
			addBtn("pv_oauth_stop", cancelR, "Cancel", false, false, true, func() {
				routerMgr.CancelOAuth()
			})
			statusLeft = cancelR.right + 10
		}

		copyURIR := rect{left: addCard.right - 132, top: addCard.top + 52, right: addCard.right - 12, bottom: addCard.top + 82}
		addBtn("pv_copy_uri", copyURIR, "Copy Redirect URI", false, false, false, func() {
			_ = setClipboardText(hwnd, router.OAuthCallbackURL)
		})

		statusTxt := "Redirect URI: " + router.OAuthCallbackURL
		statusCol := theme.TextMuted
		if snap.OAuthStatus != "" && hasOurOAuth {
			statusTxt = snap.OAuthStatus
			statusCol = oauthStatusColor(snap.OAuthStatus)
		}
		drawTextAt(hdc, statusTxt, rect{left: statusLeft, top: signR.top, right: copyURIR.left - 10, bottom: signR.bottom}, statusCol, titleFont, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
	} else {
		// One-time OAuth app setup (saves Client ID so future sign-ins are one click).
		showOrHideEdit(pw.labelEdit, false)
		showOrHideEdit(pw.keyEdit, false)
		if hasOAuthClient && !needsSecret {
			addBtn("pv_oauth_cancel", rect{left: addCard.right - 230, top: addCard.top + 8, right: addCard.right - 154, bottom: addCard.top + 34}, "Done", false, false, false, func() {
				pw.editingOAuth = false
				procInvalidateRect.Call(hwnd, 0, 0)
			})
		}
		if hasOAuthClient {
			clearX := addCard.right - 236
			if !needsSecret {
				clearX = addCard.right - 318
			}
			addBtn("pv_oauth_clear", rect{left: clearX, top: addCard.top + 8, right: clearX + 76, bottom: addCard.top + 34}, "Clear ID", false, false, true, func() {
				routerMgr.SetOAuthAppConfig(pw.provider, router.OAuthAppConfig{})
				clearEditStr(pw.clientIDEdit)
				clearEditStr(pw.clientSecEdit)
				pw.oauthLoaded = true
				pw.editingOAuth = true
				procInvalidateRect.Call(hwnd, 0, 0)
			})
		}
		addBtn("pv_oauth_help", rect{left: addCard.right - 146, top: addCard.top + 8, right: addCard.right - 12, bottom: addCard.top + 34}, "OAuth Credentials", false, false, false, func() {
			openExternalURL(meta.OAuthSetupURL)
		})

		lblY := addCard.top + 42
		splitX := addCard.left + (addCard.right-addCard.left)/2 + 40
		drawTextAt(hdc, "Your OAuth Client ID (one-time setup)", rect{left: addCard.left + 16, top: lblY, right: splitX, bottom: lblY + 18}, theme.TextMuted, titleFont, dtLeft|dtVCenter|dtSingleLine)
		drawTextAt(hdc, "Client Secret (required by Google)", rect{left: splitX + 12, top: lblY, right: addCard.right - 150, bottom: lblY + 18}, theme.TextMuted, titleFont, dtLeft|dtVCenter|dtSingleLine)

		rowY := lblY + 20
		cidOuter := rect{left: addCard.left + 14, top: rowY, right: splitX, bottom: rowY + 32}
		drawRoundBox(hdc, cidOuter, 6, theme.Terminal, theme.BorderStrong)
		ensureProvEdit(hwnd, &pw.clientIDEdit, rect{left: cidOuter.left + 8, top: cidOuter.top + 6, right: cidOuter.right - 8, bottom: cidOuter.bottom - 4}, false, "Client ID")
		showOrHideEdit(pw.clientIDEdit, true)

		secOuter := rect{left: cidOuter.right + 10, top: rowY, right: addCard.right - 150, bottom: rowY + 32}
		drawRoundBox(hdc, secOuter, 6, theme.Terminal, theme.BorderStrong)
		ensureProvEdit(hwnd, &pw.clientSecEdit, rect{left: secOuter.left + 8, top: secOuter.top + 6, right: secOuter.right - 8, bottom: secOuter.bottom - 4}, true, "Client Secret")
		showOrHideEdit(pw.clientSecEdit, true)

		if !pw.oauthLoaded {
			pw.oauthLoaded = true
			setEditStr(pw.clientIDEdit, appCfg.ClientID)
			setEditStr(pw.clientSecEdit, appCfg.ClientSecret)
		}

		signLbl := "Save & Sign in"
		if snap.OAuthPending && hasOurOAuth {
			signLbl = "Waiting..."
		}
		addBtn("pv_oauth_go", rect{left: addCard.right - 140, top: rowY, right: addCard.right - 12, bottom: rowY + 32}, signLbl, false, true, false, func() {
			cid := readEditStr(pw.clientIDEdit)
			csec := readEditStr(pw.clientSecEdit)
			routerMgr.SetOAuthAppConfig(pw.provider, router.OAuthAppConfig{
				ClientID:     cid,
				ClientSecret: csec,
			})
			if pw.provider == router.ProviderGoogle && csec == "" {
				procInvalidateRect.Call(hwnd, 0, 0)
				return
			}
			if err := routerMgr.StartOAuthFlow(pw.provider, openExternalURL); err == nil {
				pw.editingOAuth = false
			}
			procInvalidateRect.Call(hwnd, 0, 0)
		})

		hintTxt := "Redirect URI: " + router.OAuthCallbackURL + "  (for Web clients, or use Desktop app type)"
		if needsSecret {
			hintTxt = "Paste your Google Client Secret above, then click Save & Sign in."
		}
		hintCol := theme.TextMuted
		if snap.OAuthStatus != "" && hasOurOAuth {
			hintTxt = snap.OAuthStatus
			hintCol = oauthStatusColor(snap.OAuthStatus)
		}
		copyURIR := rect{left: addCard.right - 132, top: rowY + 38, right: addCard.right - 12, bottom: addCard.bottom - 8}
		addBtn("pv_copy_uri2", copyURIR, "Copy Redirect URI", false, false, false, func() {
			_ = setClipboardText(hwnd, router.OAuthCallbackURL)
		})
		drawTextAt(hdc, hintTxt, rect{left: addCard.left + 16, top: rowY + 38, right: copyURIR.left - 10, bottom: addCard.bottom - 8}, hintCol, titleFont, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
	}

	// ---- Accounts Table ----
	var accts []router.Account
	for _, a := range snap.Accounts {
		if a.Provider == pw.provider {
			accts = append(accts, a)
		}
	}
	acctArea := rect{left: pad, top: addCard.bottom + 12, right: w - pad, bottom: addCard.bottom + 210}
	hdrH := int32(32)
	drawTableCard(hdc, acctArea, hdrH, theme.Popup)
	colActHdrRight := acctArea.right - 14
	colStatusHdrLeft := acctArea.right - 434
	drawTextAt(hdc, fmt.Sprintf("CONNECTED ACCOUNTS  (%d)", len(accts)), rect{left: acctArea.left + 14, top: acctArea.top, right: colStatusHdrLeft - 8, bottom: acctArea.top + hdrH}, theme.TextMuted, titleFont, dtLeft|dtVCenter|dtSingleLine)
	drawTextAt(hdc, "STATUS & QUOTA", rect{left: colStatusHdrLeft, top: acctArea.top, right: acctArea.right - 270, bottom: acctArea.top + hdrH}, theme.TextMuted, titleFont, dtLeft|dtVCenter|dtSingleLine)
	drawTextAt(hdc, "ACTIONS", rect{left: acctArea.right - 266, top: acctArea.top, right: colActHdrRight, bottom: acctArea.top + hdrH}, theme.TextMuted, titleFont, dtVCenter|dtSingleLine|2)

	aTop := acctArea.top + hdrH + 2
	aBot := acctArea.bottom - 4
	if len(accts) == 0 {
		emptyMsg := "No accounts added yet. Paste an API key above to get started."
		if pw.oauthMode {
			if isChatGPT {
				emptyMsg = "No ChatGPT accounts connected yet. Click Sign in with ChatGPT above."
			} else {
				emptyMsg = "No accounts connected yet. Complete OAuth sign-in above to get started."
			}
		}
		drawTextAt(hdc, emptyMsg, rect{left: acctArea.left + 12, top: aTop, right: acctArea.right - 12, bottom: aBot}, theme.TextMuted, titleFont, dtCenter|dtVCenter|dtSingleLine|dtEndEllipsis)
	} else {
		rowH := int32(44)
		maxSc := int32(len(accts))*rowH - (aBot - aTop)
		if maxSc < 0 {
			maxSc = 0
		}
		if pw.acctScroll > maxSc {
			pw.acctScroll = maxSc
		}
		if pw.acctScroll < 0 {
			pw.acctScroll = 0
		}
		rowRight := acctArea.right - 2
		if maxSc > 0 {
			rowRight = acctArea.right - 9
		}
		nowMs := time.Now().UnixMilli()
		y := aTop - pw.acctScroll
		for i, a := range accts {
			if y >= aTop && y+rowH <= aBot+2 {
				rr := rect{left: acctArea.left + 2, top: y, right: rowRight, bottom: y + rowH}
				if i%2 == 1 {
					fillSolidRect(hdc, rr, theme.RowAlt)
				}
				drawRowDivider(hdc, acctArea.left+12, rowRight-8, rr.bottom-1)

				stTxt := a.StatusText(nowMs)
				stFg, stBg := theme.Green, theme.BadgeGreenBg
				if !a.Enabled {
					stFg, stBg = theme.TextMuted, theme.BadgeNeutralBg
				} else if stTxt == "Re-auth needed" {
					stFg, stBg = theme.Red, theme.BadgeRedBg
				} else if a.CooldownUntilMs > nowMs {
					stFg, stBg = theme.Yellow, theme.BadgeYellowBg
				}
				at := a.EffectiveAuthType()
				badge, bFg, bBg, bW := "KEY", theme.Text, theme.BadgeNeutralBg, int32(40)
				if at == router.AuthCodexOAuth {
					badge, bFg, bBg, bW = "CODEX", theme.Blue, theme.BadgeBlueBg, int32(54)
				} else if at == router.AuthChatGPTSIWC {
					badge, bFg, bBg, bW = "SIWC", theme.Green, theme.BadgeGreenBg, int32(46)
				} else if at == router.AuthOAuth {
					badge, bFg, bBg, bW = "OAUTH", theme.Blue, theme.BadgeBlueBg, int32(54)
				}

				aid := a.ID
				rightBtnX := rowRight - 8
				cy := (rr.top + rr.bottom) / 2
				addBtn("rm_"+aid, rect{left: rightBtnX - 64, top: cy - 13, right: rightBtnX, bottom: cy + 13}, "Remove", false, false, true, func() { routerMgr.RemoveAccount(aid) })
				rightBtnX -= 70
				addBtn("tst_"+aid, rect{left: rightBtnX - 50, top: cy - 13, right: rightBtnX, bottom: cy + 13}, "Test", false, false, false, func() { routerMgr.TestAccount(aid) })
				rightBtnX -= 56
				togLbl := "Disable"
				if !a.Enabled {
					togLbl = "Enable"
				}
				addBtn("tog_"+aid, rect{left: rightBtnX - 62, top: cy - 13, right: rightBtnX, bottom: cy + 13}, togLbl, !a.Enabled, false, false, func() { routerMgr.ToggleAccount(aid) })
				rightBtnX -= 68
				if at == router.AuthCodexOAuth {
					addBtn("re_"+aid, rect{left: rightBtnX - 62, top: cy - 13, right: rightBtnX, bottom: cy + 13}, "Re-auth", false, false, false, func() {
						_ = routerMgr.StartCodexOAuth(aid, openExternalURL)
					})
					rightBtnX -= 68
				} else if at == router.AuthChatGPTSIWC {
					addBtn("re_"+aid, rect{left: rightBtnX - 62, top: cy - 13, right: rightBtnX, bottom: cy + 13}, "Re-auth", false, false, false, func() {
						_ = routerMgr.StartChatGPTSIWC(aid, openExternalURL)
					})
					rightBtnX -= 68
				}

				// Status pill + compact quota / request count stacked cleanly inside the row
				stLeft := rightBtnX - 156
				if stLeft < rr.left+170 {
					stLeft = rr.left + 170
				}
				stPillW := int32(108)
				if stTxt == "Ready" || stTxt == "Disabled" {
					stPillW = 64
				}
				drawPill(hdc, rect{left: stLeft, top: rr.top + 5, right: stLeft + stPillW, bottom: rr.top + 22}, stTxt, stFg, stBg, theme.BorderStrong)
				subRight := fmt.Sprintf("%d req", a.TotalRequests)
				if a.QuotaSummary != "" {
					subRight = a.QuotaSummary
				}
				drawTextAt(hdc, subRight, rect{left: stLeft + 2, top: rr.top + 23, right: rightBtnX - 6, bottom: rr.bottom - 3}, theme.TextMuted, titleFont, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)

				// Account label + auth pill + masked key/email
				drawPill(hdc, rect{left: rr.left + 12, top: cy - 10, right: rr.left + 12 + bW, bottom: cy + 10}, badge, bFg, bBg, theme.BorderStrong)
				nameLeft := rr.left + 12 + bW + 10
				drawTextAt(hdc, a.Label, rect{left: nameLeft, top: rr.top + 4, right: stLeft - 10, bottom: rr.top + 24}, theme.TextBright, titleFont, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
				drawTextAt(hdc, a.MaskedKey(), rect{left: nameLeft, top: rr.top + 22, right: stLeft - 10, bottom: rr.bottom - 3}, theme.TextMuted, consoleFont, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
			}
			y += rowH
		}
		drawTableScrollbar(hdc, acctArea.right-2, aTop+2, aBot-2, pw.acctScroll, maxSc)
	}

	// ---- Responding Models Table ----
	var mods []router.ModelStatus
	for _, ms := range snap.Models {
		if ms.Provider == pw.provider && ms.Healthy {
			mods = append(mods, ms)
		}
	}
	modArea := rect{left: pad, top: acctArea.bottom + 12, right: w - pad, bottom: h - 14}
	drawTableCard(hdc, modArea, hdrH, theme.Popup)
	drawTextAt(hdc, fmt.Sprintf("RESPONDING MODELS  (%d)", len(mods)), rect{left: modArea.left + 14, top: modArea.top, right: modArea.right - 130, bottom: modArea.top + hdrH}, theme.TextMuted, titleFont, dtLeft|dtVCenter|dtSingleLine)
	pLbl := "Probe Models"
	if snap.Probing {
		pLbl = "Probing..."
	}
	addBtn("pv_probe", rect{left: modArea.right - 116, top: modArea.top + 4, right: modArea.right - 8, bottom: modArea.top + hdrH - 4}, pLbl, false, false, false, func() {
		routerMgr.ProbeAll(pw.provider)
	})

	mTop := modArea.top + hdrH + 2
	mBot := modArea.bottom - 4
	if len(mods) == 0 {
		msg := "Only models that respond to a live probe are listed here."
		if isChatGPT {
			msg = "Codex models load automatically from your account's live catalog."
		}
		if snap.Probing {
			msg = "Probing models..."
		}
		drawTextAt(hdc, msg, rect{left: modArea.left + 12, top: mTop, right: modArea.right - 12, bottom: mBot}, theme.TextMuted, titleFont, dtCenter|dtVCenter|dtSingleLine|dtEndEllipsis)
	} else {
		rowH := int32(28)
		maxSc := int32(len(mods))*rowH - (mBot - mTop)
		if maxSc < 0 {
			maxSc = 0
		}
		if pw.modScroll > maxSc {
			pw.modScroll = maxSc
		}
		if pw.modScroll < 0 {
			pw.modScroll = 0
		}
		rowRight := modArea.right - 2
		if maxSc > 0 {
			rowRight = modArea.right - 9
		}
		y := mTop - pw.modScroll
		for i, ms := range mods {
			if y >= mTop && y+rowH <= mBot+2 {
				rr := rect{left: modArea.left + 2, top: y, right: rowRight, bottom: y + rowH}
				if i%2 == 1 {
					fillSolidRect(hdc, rr, theme.RowAlt)
				}
				drawRowDivider(hdc, modArea.left+12, rowRight-8, rr.bottom-1)
				drawStatusDot(hdc, modArea.left+18, (rr.top+rr.bottom)/2, 3, theme.Green)
				drawTextAt(hdc, ms.FullID, rect{left: modArea.left + 28, top: y, right: rowRight - 104, bottom: y + rowH}, theme.TextBright, consoleFont, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
				latTxt := fmt.Sprintf("%d ms", ms.LatencyMs)
				lFg, lBg := theme.Green, theme.BadgeGreenBg
				if ms.LatencyMs == 0 {
					latTxt = "catalog"
					lFg, lBg = theme.Blue, theme.BadgeBlueBg
				}
				drawPill(hdc, rect{left: rowRight - 88, top: y + 4, right: rowRight - 10, bottom: y + rowH - 5}, latTxt, lFg, lBg, theme.BorderStrong)
			}
			y += rowH
		}
		drawTableScrollbar(hdc, modArea.right-2, mTop+2, mBot-2, pw.modScroll, maxSc)
	}
}

func providerWndProc(hwnd uintptr, message uint32, wParam, lParam uintptr) uintptr {
	pw := findProviderWin(hwnd)
	switch message {
	case wmCtlColorEdit:
		if pw != nil && (lParam == pw.labelEdit || lParam == pw.keyEdit || lParam == pw.clientIDEdit || lParam == pw.clientSecEdit) {
			procSetBkColor.Call(wParam, uintptr(theme.Terminal))
			procSetTextColor.Call(wParam, uintptr(theme.TextBright))
			return terminalBrush
		}
	case wmAppProvChange:
		procInvalidateRect.Call(hwnd, 0, 0)
		return 0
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
		return htClient
	case wmKeyDown:
		if wParam == vkEscape {
			backToServerTab()
			return 0
		}
	case wmGetMinMaxInfo:
		mmi := (*minMaxInfo)(unsafe.Pointer(lParam))
		mmi.ptMinTrackSize.x = provMinW
		mmi.ptMinTrackSize.y = provMinH
		return 0
	case wmMouseWheel:
		if pw != nil {
			delta := int16((wParam >> 16) & 0xFFFF)
			step := int32(28)
			if delta > 0 {
				step = -step
			}
			pt := point{x: lowWord(lParam), y: highWord(lParam)}
			procScreenToClient.Call(hwnd, uintptr(unsafe.Pointer(&pt)))
			if pt.y < titleBarHeight+310 {
				pw.acctScroll += step
			} else {
				pw.modScroll += step
			}
			procInvalidateRect.Call(hwnd, 0, 0)
			return 0
		}
	case wmMouseMove:
		if pw != nil {
			if !pw.tracking {
				tme := trackMouseEventStruct{cbSize: uint32(unsafe.Sizeof(trackMouseEventStruct{})), dwFlags: tmeLeave, hwndTrack: hwnd}
				procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tme)))
				pw.tracking = true
			}
			x, y := lowWord(lParam), highWord(lParam)
			hover := ""
			for i := len(pw.hits) - 1; i >= 0; i-- {
				if inRect(pw.hits[i].r, x, y) {
					hover = pw.hits[i].id
					break
				}
			}
			if hover != pw.hoverID {
				pw.hoverID = hover
				procInvalidateRect.Call(hwnd, 0, 0)
			}
			return 0
		}
	case wmMouseLeave:
		if pw != nil {
			pw.tracking = false
			if pw.hoverID != "" {
				pw.hoverID = ""
				procInvalidateRect.Call(hwnd, 0, 0)
			}
			return 0
		}
	case wmLButtonUp:
		if pw != nil {
			x, y := lowWord(lParam), highWord(lParam)
			for i := len(pw.hits) - 1; i >= 0; i-- {
				if inRect(pw.hits[i].r, x, y) {
					pw.hits[i].onClick()
					return 0
				}
			}
			return 0
		}
	case wmEraseBkgnd:
		return 1
	case wmPaint:
		if pw != nil {
			paintProviderWin(pw)
			return 0
		}
	case wmSize:
		procInvalidateRect.Call(hwnd, 0, 0)
	case wmDestroy:
		if pw != nil {
			pw.hwnd = 0
			pw.labelEdit = 0
			pw.keyEdit = 0
			pw.clientIDEdit = 0
			pw.clientSecEdit = 0
			pw.oauthLoaded = false
			delete(provWindows, pw.provider)
		}
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(message), wParam, lParam)
	return ret
}
