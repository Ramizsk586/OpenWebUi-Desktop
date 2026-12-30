package win32

import (
	"fmt"
	"strings"
	"syscall"
	"unsafe"

	"openwebui-desktop/src/localai"
	"openwebui-desktop/src/ngrok"
	"openwebui-desktop/src/router"
	"openwebui-desktop/src/theme"
)

const (
	wmMouseWheel       = 0x020A
	wmAppLocalAIChange = wmApp + 14

	localAIWinClass = "OpenWebUiLocalAIWindowClass"
	localAIW        = 940
	localAIH        = 660
	localAIMinW     = 860
	localAIMinH     = 580

	laTabBarY    = 46
	laTabBarH    = 32
	laStripY     = 84
	laStripH     = 34
	laContentTop = 126
	laFooterH    = 34
	laRowH       = 48
	laPadX       = 16

	laViewModels = 0
	laViewLogs   = 1
	laViewServer = 2
	laViewModel  = 3
	laViewNgrok  = 4
	laViewRouter = 5

	ngrokSetupURL = "https://dashboard.ngrok.com/get-started/share-localhost"
)

type hitBox struct {
	id      string
	r       rect
	onClick func()
}

var (
	localAIMgr      *localai.Manager
	ngrokMgr        *ngrok.Manager
	localAIHwnd     uintptr
	localAIReg      bool
	localAIView     = laViewModels
	localAIConfigM  *localai.ModelFile
	localAIScroll   int32
	localAILogScrl  int32
	ngrokLogScrl    int32
	ngrokCopied     bool
	localAIHits     []hitBox
	localAIHoverID  string
	localAITracking bool
	localAIWndProc  uintptr
	toolsPopupOpen  bool
	activeProvPopup router.ProviderID
)

func calcModalRect(parent uintptr, prefW, prefH int32) rect {
	var cr rect
	procGetClientRect.Call(parent, uintptr(unsafe.Pointer(&cr)))
	availW := cr.right - 36
	availH := (cr.bottom - titleBarHeight) - 32
	if availW < 300 {
		availW = cr.right - 8
	}
	if availH < 220 {
		availH = cr.bottom - titleBarHeight - 8
	}
	mw := prefW
	if mw > availW {
		mw = availW
	}
	mh := prefH
	if mh > availH {
		mh = availH
	}
	if mw < 240 {
		mw = 240
	}
	if mh < 180 {
		mh = 180
	}
	x := (cr.right - mw) / 2
	y := titleBarHeight + ((cr.bottom-titleBarHeight)-mh)/2
	if x < 0 {
		x = 0
	}
	if y < titleBarHeight {
		y = titleBarHeight
	}
	return rect{left: x, top: y, right: x + mw, bottom: y + mh}
}

func applyRoundedModalRegion(hwnd uintptr, w, h int32) {
	rgn, _, _ := procCreateRoundRectRgn.Call(0, 0, uintptr(w+1), uintptr(h+1), 24, 24)
	if rgn != 0 {
		ret, _, _ := procSetWindowRgn.Call(hwnd, rgn, 1)
		if ret == 0 {
			procDeleteObject.Call(rgn)
		}
	}
}

func drawModalBorder(hdc uintptr, w, h int32) {
	nb, _, _ := procGetStockObject.Call(5) // NULL_BRUSH
	pen, _, _ := procCreatePen.Call(psSolid, 1, uintptr(theme.BorderStrong))
	ob, _, _ := procSelectObject.Call(hdc, nb)
	op, _, _ := procSelectObject.Call(hdc, pen)
	procRoundRect.Call(hdc, 0, 0, uintptr(w), uintptr(h), 24, 24)
	procSelectObject.Call(hdc, ob)
	procSelectObject.Call(hdc, op)
	procDeleteObject.Call(pen)
}

func syncMainBackgroundForModal(open bool) {
	if mainHwnd == 0 {
		return
	}
	if open {
		if webHostHwnd != 0 {
			procShowWindow.Call(webHostHwnd, swHide)
		}
		if consoleHwnd != 0 {
			procShowWindow.Call(consoleHwnd, swHide)
		}
	} else {
		if webMode && webHostHwnd != 0 && !showingLog {
			procShowWindow.Call(webHostHwnd, swShow)
			procSetWindowPos.Call(webHostHwnd, 0, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
			layoutWebView(mainHwnd)
		} else if consoleMode && consoleHwnd != 0 {
			procShowWindow.Call(consoleHwnd, swShow)
			procSetWindowPos.Call(consoleHwnd, 0, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
			layoutConsole(mainHwnd)
			procSendMessageW.Call(consoleHwnd, emScrollCaret, 0, 0)
			procInvalidateRect.Call(consoleHwnd, 0, 1)
		}
	}
	invalidateAll(mainHwnd)
}

func layoutToolsPopups(parent uintptr) {
	if !toolsPopupOpen || parent == 0 {
		return
	}
	if activeProvPopup != "" {
		if pw, ok := provWindows[activeProvPopup]; ok && pw.hwnd != 0 {
			mr := calcModalRect(parent, provWinW, provWinH)
			w, h := mr.right-mr.left, mr.bottom-mr.top
			procMoveWindow.Call(pw.hwnd, uintptr(mr.left), uintptr(mr.top), uintptr(w), uintptr(h), 1)
			applyRoundedModalRegion(pw.hwnd, w, h)
			procInvalidateRect.Call(pw.hwnd, 0, 0)
		}
		return
	}
	if localAIHwnd != 0 {
		mr := calcModalRect(parent, localAIW, localAIH)
		w, h := mr.right-mr.left, mr.bottom-mr.top
		procMoveWindow.Call(localAIHwnd, uintptr(mr.left), uintptr(mr.top), uintptr(w), uintptr(h), 1)
		applyRoundedModalRegion(localAIHwnd, w, h)
		invalidateLocalAI()
	}
}

func closeToolsPopups(hwnd uintptr) {
	if !toolsPopupOpen && localAIHwnd == 0 && activeProvPopup == "" {
		return
	}
	toolsPopupOpen = false
	activeProvPopup = ""
	hideNgrokTokenEdit()
	for _, pw := range provWindows {
		if pw.hwnd != 0 {
			procShowWindow.Call(pw.hwnd, swHide)
		}
	}
	if localAIHwnd != 0 {
		procShowWindow.Call(localAIHwnd, swHide)
	}
	syncMainBackgroundForModal(false)
	_ = hwnd
}

func backToServerTab() {
	if activeProvPopup != "" {
		if pw, ok := provWindows[activeProvPopup]; ok && pw.hwnd != 0 {
			procShowWindow.Call(pw.hwnd, swHide)
		}
		activeProvPopup = ""
	}
	localAIView = laViewRouter
	if localAIHwnd != 0 && toolsPopupOpen {
		layoutToolsPopups(mainHwnd)
		procShowWindow.Call(localAIHwnd, swShow)
		procSetFocus.Call(localAIHwnd)
		invalidateLocalAI()
	}
	if mainHwnd != 0 {
		invalidateAll(mainHwnd)
	}
}

func initLocalAIManager() {
	if localAIMgr == nil {
		localAIMgr = localai.NewManager(func() {
			if localAIHwnd != 0 {
				procPostMessageW.Call(localAIHwnd, wmAppLocalAIChange, 0, 0)
			}
		})
	}
	if ngrokMgr == nil {
		ngrokMgr = ngrok.NewManager(func() {
			if localAIHwnd != 0 {
				procPostMessageW.Call(localAIHwnd, wmAppLocalAIChange, 0, 0)
			}
		})
	}
	initRouterManager()
}

func shutdownLocalAI() {
	if localAIMgr != nil {
		localAIMgr.ShutdownOwned()
	}
	if ngrokMgr != nil {
		ngrokMgr.StopTunnel()
	}
	if routerMgr != nil {
		routerMgr.Stop()
	}
}

func openLocalModelsWindow() {
	openToolsWindow(laViewModels)
}

func openNgrokWindow() {
	openToolsWindow(laViewNgrok)
}

func openServerWindow() {
	openToolsWindow(laViewRouter)
}

func openToolsWindow(initialView int) {
	initLocalAIManager()
	settingsOpen = false
	hoverSetting = -1
	quickMenuOpen = false
	hoverQuick = -1
	localAIView = initialView
	localAIConfigM = nil
	activeProvPopup = ""
	for _, pw := range provWindows {
		if pw.hwnd != 0 {
			procShowWindow.Call(pw.hwnd, swHide)
		}
	}
	if initialView == laViewNgrok {
		ngrokCopied = false
	} else {
		hideNgrokTokenEdit()
	}

	toolsPopupOpen = true
	syncMainBackgroundForModal(true)

	if localAIHwnd != 0 {
		layoutToolsPopups(mainHwnd)
		procShowWindow.Call(localAIHwnd, swShow)
		if initialView == laViewNgrok {
			ngrokMgr.CheckInstalled()
		} else {
			localAIMgr.RefreshAll()
		}
		invalidateLocalAI()
		return
	}

	className, err := syscall.UTF16PtrFromString(localAIWinClass)
	if err != nil {
		toolsPopupOpen = false
		syncMainBackgroundForModal(false)
		return
	}
	title, _ := syscall.UTF16PtrFromString("Local Models")

	if !localAIReg {
		localAIWndProc = syscall.NewCallback(localAIProc)
		wc := wndClassExW{
			size:      uint32(unsafe.Sizeof(wndClassExW{})),
			wndProc:   localAIWndProc,
			instance:  hInstance,
			icon:      appIcon,
			cursor:    mustArrowCursor(),
			className: className,
			iconSm:    appIcon,
		}
		if atom, _, _ := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
			toolsPopupOpen = false
			syncMainBackgroundForModal(false)
			return
		}
		localAIReg = true
	}

	mr := calcModalRect(mainHwnd, localAIW, localAIH)
	mw, mh := mr.right-mr.left, mr.bottom-mr.top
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
		toolsPopupOpen = false
		syncMainBackgroundForModal(false)
		return
	}
	localAIHwnd = hwnd
	applyRoundedModalRegion(hwnd, mw, mh)
	procUpdateWindow.Call(hwnd)
	if initialView == laViewNgrok {
		ngrokMgr.CheckInstalled()
	} else {
		localAIMgr.RefreshAll()
	}
}

var (
	procGetWindowRect = user32.NewProc("GetWindowRect")
	procSetFocus      = user32.NewProc("SetFocus")
)

func mustArrowCursor() uintptr {
	c, _, _ := procLoadCursorW.Call(0, uintptr(idcArrow))
	return c
}

func inRect(r rect, x, y int32) bool {
	return x >= r.left && x < r.right && y >= r.top && y < r.bottom
}

func drawTextAt(hdc uintptr, s string, r rect, color uint32, font uintptr, flags uintptr) {
	if font != 0 {
		old, _, _ := procSelectObject.Call(hdc, font)
		defer procSelectObject.Call(hdc, old)
	}
	procSetBkMode.Call(hdc, transparentBk)
	procSetTextColor.Call(hdc, uintptr(color))
	ptr, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		return
	}
	procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(ptr)), ^uintptr(0), uintptr(unsafe.Pointer(&r)), flags|dtNoPrefix)
}

func addLocalAIButton(hdc uintptr, id string, r rect, label string, active, primary, danger bool, font uintptr) {
	bg, border, fg := theme.Input, theme.BorderStrong, theme.Text
	hovered := localAIHoverID == id
	switch {
	case danger:
		bg, border, fg = theme.RGB(86, 48, 44), theme.RGB(140, 62, 54), theme.TextBright
		if hovered {
			bg, border = theme.CloseHover, theme.CloseHover
			fg = theme.White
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
	drawTextAt(hdc, label, r, fg, font, dtCenter|dtVCenter|dtSingleLine)
}

func registerHit(id string, r rect, fn func()) {
	localAIHits = append(localAIHits, hitBox{id: id, r: r, onClick: fn})
}

func paintLocalAI(hwnd uintptr) {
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

	localAIHits = localAIHits[:0]
	snap := localAIMgr.Snapshot()
	backend := snap.Config.Backend

	// Main popup body
	fillSolidRect(hdc, rect{left: 0, top: titleBarHeight, right: w, bottom: h}, theme.Body)

	// ---- Popup Header ----
	fillSolidRect(hdc, rect{left: 0, top: 0, right: w, bottom: titleBarHeight}, theme.TitleBar)
	fillSolidRect(hdc, rect{left: 0, top: titleBarHeight - 1, right: w, bottom: titleBarHeight}, theme.Border)

	textLeft := int32(14)
	if appIcon != 0 {
		procDrawIconEx.Call(hdc, 10, (titleBarHeight-18)/2, appIcon, 18, 18, 0, 0, 3)
		textLeft = 34
	}
	titleTxt := "Local Models"
	if localAIView == laViewNgrok {
		titleTxt = "Ngrok"
	} else if localAIView == laViewRouter {
		titleTxt = "API Router"
	}
	measure := rect{left: textLeft, top: 0, right: textLeft + 180, bottom: titleBarHeight}
	if titleFont != 0 {
		oldF, _, _ := procSelectObject.Call(hdc, titleFont)
		tPtr, _ := syscall.UTF16PtrFromString(titleTxt)
		procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(tPtr)), ^uintptr(0), uintptr(unsafe.Pointer(&measure)), dtLeft|dtVCenter|dtSingleLine|dtCalcRect)
		procSelectObject.Call(hdc, oldF)
	}
	drawTextAt(hdc, titleTxt, rect{left: textLeft, top: 0, right: measure.right + 4, bottom: titleBarHeight}, theme.TextBright, titleFont, dtLeft|dtVCenter|dtSingleLine)

	dotColor := theme.TextMuted
	statusLabel := snap.Status.Label()
	if localAIView == laViewNgrok {
		ngS := ngrokMgr.Snapshot()
		statusLabel = ngS.Status.Label()
		switch ngS.Status {
		case ngrok.StatusRunning:
			dotColor = theme.Green
		case ngrok.StatusStarting, ngrok.StatusInstalling:
			dotColor = theme.Yellow
		}
	} else if localAIView == laViewRouter {
		rtS := routerMgr.Snapshot()
		statusLabel = rtS.Status.Label()
		if rtS.Status == router.StatusRunning {
			dotColor = theme.Green
		} else if rtS.Probing {
			dotColor = theme.Yellow
			statusLabel = "Probing"
		}
	} else {
		switch snap.Status {
		case localai.StatusRunning:
			dotColor = theme.Green
		case localai.StatusStarting, localai.StatusInstalling:
			dotColor = theme.Yellow
		}
	}
	db, _, _ := procCreateSolidBrush.Call(uintptr(dotColor))
	dp, _, _ := procCreatePen.Call(psSolid, 1, uintptr(dotColor))
	odb, _, _ := procSelectObject.Call(hdc, db)
	odp, _, _ := procSelectObject.Call(hdc, dp)
	dotX := measure.right + 12
	dotY := int32((titleBarHeight - 8) / 2)
	procEllipse.Call(hdc, uintptr(dotX), uintptr(dotY), uintptr(dotX+8), uintptr(dotY+8))
	procSelectObject.Call(hdc, odb)
	procSelectObject.Call(hdc, odp)
	procDeleteObject.Call(db)
	procDeleteObject.Call(dp)

	drawTextAt(hdc, statusLabel, rect{left: dotX + 14, top: 0, right: dotX + 120, bottom: titleBarHeight}, theme.TextMuted, titleFont, dtLeft|dtVCenter|dtSingleLine)

	// Modal close button (×) — matches Ctrl+N / Settings popup style
	btnClsR := rect{left: w - 36, top: 4, right: w - 8, bottom: titleBarHeight - 4}
	cCol := theme.TextMuted
	if localAIHoverID == "cap_close" {
		drawRoundBox(hdc, btnClsR, 6, theme.BtnHover, theme.BtnHover)
		cCol = theme.White
	}
	cp, _, _ := procCreatePen.Call(psSolid, 1, uintptr(cCol))
	op, _, _ := procSelectObject.Call(hdc, cp)
	ccx, ccy := (btnClsR.left+btnClsR.right)/2, (btnClsR.top+btnClsR.bottom)/2
	drawLine(hdc, ccx-4, ccy-4, ccx+4, ccy+4)
	drawLine(hdc, ccx-4, ccy+4, ccx+4, ccy-4)
	procSelectObject.Call(hdc, op)
	procDeleteObject.Call(cp)
	registerHit("cap_close", btnClsR, func() { closeToolsPopups(mainHwnd) })

	// ---- Backend Tabs + Ngrok + Server + Right Actions ----
	tx := int32(laPadX)
	for _, b := range []localai.Backend{localai.BackendLMStudio, localai.BackendOllama, localai.BackendLlamaCpp} {
		tw := int32(84)
		tr := rect{left: tx, top: laTabBarY, right: tx + tw, bottom: laTabBarY + laTabBarH}
		id := "tab_" + string(b)
		bCopy := b
		addLocalAIButton(hdc, id, tr, b.Label(), localAIView != laViewNgrok && localAIView != laViewRouter && backend == b, false, false, titleFont)
		registerHit(id, tr, func() {
			hideNgrokTokenEdit()
			localAIView = laViewModels
			localAIConfigM = nil
			localAIScroll = 0
			localAIMgr.SetBackend(bCopy)
		})
		tx += tw + 6
	}
	ngTabR := rect{left: tx, top: laTabBarY, right: tx + 68, bottom: laTabBarY + laTabBarH}
	addLocalAIButton(hdc, "tab_ngrok", ngTabR, "Ngrok", localAIView == laViewNgrok, false, false, titleFont)
	registerHit("tab_ngrok", ngTabR, func() {
		localAIView = laViewNgrok
		localAIConfigM = nil
		ngrokCopied = false
		ngrokMgr.CheckInstalled()
		invalidateLocalAI()
	})
	tx += 74

	svTabR := rect{left: tx, top: laTabBarY, right: tx + 70, bottom: laTabBarY + laTabBarH}
	addLocalAIButton(hdc, "tab_server", svTabR, "Server", localAIView == laViewRouter, false, false, titleFont)
	registerHit("tab_server", svTabR, func() {
		hideNgrokTokenEdit()
		localAIView = laViewRouter
		localAIConfigM = nil
		routerCopied = false
		invalidateLocalAI()
	})

	rx := w - laPadX
	if localAIView == laViewRouter {
		rtSnap := routerMgr.Snapshot()
		if rtSnap.Status == router.StatusRunning {
			sr := rect{left: rx - 106, top: laTabBarY, right: rx, bottom: laTabBarY + laTabBarH}
			addLocalAIButton(hdc, "rt_stop_top", sr, "Stop Server", false, false, true, titleFont)
			registerHit("rt_stop_top", sr, func() { routerCopied = false; routerMgr.Stop() })
		} else {
			sr := rect{left: rx - 106, top: laTabBarY, right: rx, bottom: laTabBarY + laTabBarH}
			addLocalAIButton(hdc, "rt_start_top", sr, "Start Server", false, true, false, titleFont)
			registerHit("rt_start_top", sr, func() { routerMgr.Start() })
		}
		paintServerTab(hdc, hwnd, w, h, rtSnap)
		return
	}
	if localAIView == laViewNgrok {
		ngSnap := ngrokMgr.Snapshot()
		if ngSnap.Status == ngrok.StatusRunning || ngSnap.Status == ngrok.StatusStarting {
			sr := rect{left: rx - 102, top: laTabBarY, right: rx, bottom: laTabBarY + laTabBarH}
			addLocalAIButton(hdc, "ng_stop_top", sr, "Stop Tunnel", false, false, true, titleFont)
			registerHit("ng_stop_top", sr, func() { ngrokMgr.StopTunnel() })
			rx -= 110
		}
		chkLbl := "Re-check"
		if ngSnap.Checking {
			chkLbl = "Checking..."
		}
		crBtn := rect{left: rx - 94, top: laTabBarY, right: rx, bottom: laTabBarY + laTabBarH}
		addLocalAIButton(hdc, "ng_recheck_top", crBtn, chkLbl, false, false, false, titleFont)
		registerHit("ng_recheck_top", crBtn, func() { ngrokMgr.CheckInstalled() })

		paintNgrokTab(hdc, hwnd, w, h, ngSnap)
		return
	}

	if snap.Status == localai.StatusRunning || snap.Status == localai.StatusStarting {
		sr := rect{left: rx - 76, top: laTabBarY, right: rx, bottom: laTabBarY + laTabBarH}
		addLocalAIButton(hdc, "act_stop", sr, "Stop", false, false, true, titleFont)
		registerHit("act_stop", sr, func() { localAIMgr.StopServer() })
		rx -= 84
	}
	srvR := rect{left: rx - 110, top: laTabBarY, right: rx, bottom: laTabBarY + laTabBarH}
	addLocalAIButton(hdc, "act_srv", srvR, "Server Settings", localAIView == laViewServer, false, false, titleFont)
	registerHit("act_srv", srvR, func() {
		if localAIView == laViewServer {
			localAIView = laViewModels
		} else {
			localAIView = laViewServer
			localAIConfigM = nil
		}
		invalidateLocalAI()
	})
	rx -= 118

	logR := rect{left: rx - 68, top: laTabBarY, right: rx, bottom: laTabBarY + laTabBarH}
	addLocalAIButton(hdc, "act_logs", logR, "Logs", localAIView == laViewLogs, false, false, titleFont)
	registerHit("act_logs", logR, func() {
		if localAIView == laViewLogs {
			localAIView = laViewModels
		} else {
			localAIView = laViewLogs
		}
		invalidateLocalAI()
	})
	rx -= 76

	refLabel := "Refresh"
	if snap.Scanning {
		refLabel = "Scanning..."
	}
	refR := rect{left: rx - 88, top: laTabBarY, right: rx, bottom: laTabBarY + laTabBarH}
	addLocalAIButton(hdc, "act_refresh", refR, refLabel, false, false, false, titleFont)
	registerHit("act_refresh", refR, func() { localAIMgr.RefreshAll() })

	// ---- Backend Detection Strip ----
	stripR := rect{left: laPadX, top: laStripY, right: w - laPadX, bottom: laStripY + laStripH}
	drawRoundBox(hdc, stripR, 8, theme.Popup, theme.Border)

	var stripText string
	var stripColor uint32 = theme.TextMuted
	switch backend {
	case localai.BackendLMStudio:
		if snap.Detected.LmsExe != "" {
			st := "OFF"
			if snap.Detected.LmsServerOn {
				st = "ON"
				stripColor = theme.Green
			}
			stripText = fmt.Sprintf("LM Studio detected  •  Server: %s  •  Port %d", st, snap.Config.Port)
		} else {
			stripText = "LM Studio CLI (lms.exe) not found. Falling back to GGUF scan."
			stripColor = theme.Yellow
		}
	case localai.BackendOllama:
		if snap.Detected.OllamaExe != "" {
			st := "Stopped"
			if snap.Detected.OllamaRunning {
				st = "Running"
				stripColor = theme.Green
			}
			stripText = fmt.Sprintf("Ollama detected  •  %s  •  Port %d", st, snap.Config.OllamaPort)
		} else {
			stripText = "Ollama not found. Install Ollama or switch to LM Studio / llama.cpp."
			stripColor = theme.Yellow
		}
	case localai.BackendLlamaCpp:
		if snap.Detected.LlamaExe != "" {
			stripColor = theme.Green
			stripText = fmt.Sprintf("llama-server detected  •  %s  •  Port %d", snap.Detected.LlamaVariant, snap.Config.Port)
		} else {
			stripText = "llama-server.exe not found. Install via winget or set path manually."
			stripColor = theme.Yellow
		}
	}

	sx := stripR.right - 8
	if backend == localai.BackendLlamaCpp {
		mdR := rect{left: sx - 92, top: stripR.top + 5, right: sx, bottom: stripR.bottom - 5}
		addLocalAIButton(hdc, "strip_mdir", mdR, "Models Dir...", false, false, false, titleFont)
		registerHit("strip_mdir", mdR, func() {
			if dir := browseFolder(hwnd, "Select your GGUF models folder"); dir != "" {
				localAIMgr.UpdateConfig(func(c *localai.Config) { c.ModelsDir = dir })
				localAIMgr.RefreshAll()
			}
		})
		sx -= 98

		spR := rect{left: sx - 80, top: stripR.top + 5, right: sx, bottom: stripR.bottom - 5}
		addLocalAIButton(hdc, "strip_lpath", spR, "Set Path...", false, false, false, titleFont)
		registerHit("strip_lpath", spR, func() {
			if p := browseExeFile(hwnd, "Select llama-server.exe"); p != "" {
				localAIMgr.UpdateConfig(func(c *localai.Config) { c.LlamaServerPath = p })
				localAIMgr.RefreshAll()
			}
		})
		sx -= 86

		if snap.Detected.LlamaExe == "" {
			instR := rect{left: sx - 122, top: stripR.top + 5, right: sx, bottom: stripR.bottom - 5}
			addLocalAIButton(hdc, "strip_inst", instR, "Install llama.cpp", false, true, false, titleFont)
			registerHit("strip_inst", instR, func() {
				localAIView = laViewLogs
				localAIMgr.InstallLlamaCpp()
			})
			sx -= 128
		}
	}
	drawTextAt(hdc, stripText, rect{left: stripR.left + 12, top: stripR.top, right: sx - 8, bottom: stripR.bottom}, stripColor, titleFont, dtLeft|dtVCenter|dtSingleLine)

	// ---- Content Area ----
	contentR := rect{left: laPadX, top: laContentTop, right: w - laPadX, bottom: h - laFooterH - 6}
	switch localAIView {
	case laViewLogs:
		paintLocalAILogs(hdc, contentR, snap)
	case laViewServer:
		paintLocalAIServerSettings(hdc, hwnd, contentR, snap)
	case laViewModel:
		paintLocalAIModelConfig(hdc, contentR, snap)
	default:
		paintLocalAIModels(hdc, contentR, snap)
	}

	// ---- Footer ----
	footR := rect{left: laPadX, top: h - laFooterH, right: w - laPadX, bottom: h}
	fillSolidRect(hdc, rect{left: laPadX, top: h - laFooterH, right: w - laPadX, bottom: h - laFooterH + 1}, theme.Border)
	summary := fmt.Sprintf("%d model(s)  •  %s total", len(snap.Models), localai.FormatBytes(snap.TotalBytes))
	drawTextAt(hdc, summary, rect{left: footR.left, top: footR.top, right: footR.left + 260, bottom: footR.bottom}, theme.TextMuted, titleFont, dtLeft|dtVCenter|dtSingleLine)
	if snap.StatusMsg != "" {
		drawTextAt(hdc, snap.StatusMsg, rect{left: footR.left + 270, top: footR.top, right: footR.right, bottom: footR.bottom}, theme.Text, titleFont, dtLeft|dtVCenter|dtSingleLine)
	}
}

func paintLocalAIModels(hdc uintptr, area rect, snap localai.Snapshot) {
	hdrH := int32(32)
	drawTableCard(hdc, area, hdrH, theme.Popup)
	colModelR := area.right - 364
	colParamC := area.right - 314
	colSizeR := area.right - 216
	colMetaR := area.right - 126
	colActR := area.right - 14

	drawTextAt(hdc, "MODEL", rect{left: area.left + 16, top: area.top, right: colModelR, bottom: area.top + hdrH}, theme.TextMuted, titleFont, dtLeft|dtVCenter|dtSingleLine)
	drawTextAt(hdc, "PARAMS", rect{left: colParamC - 32, top: area.top, right: colParamC + 32, bottom: area.top + hdrH}, theme.TextMuted, titleFont, dtCenter|dtVCenter|dtSingleLine)
	drawTextAt(hdc, "SIZE", rect{left: colSizeR - 70, top: area.top, right: colSizeR, bottom: area.top + hdrH}, theme.TextMuted, titleFont, dtVCenter|dtSingleLine|2) // DT_RIGHT=2
	drawTextAt(hdc, "INFO", rect{left: colSizeR + 8, top: area.top, right: colMetaR, bottom: area.top + hdrH}, theme.TextMuted, titleFont, dtVCenter|dtSingleLine|2)
	drawTextAt(hdc, "ACTIONS", rect{left: colMetaR + 8, top: area.top, right: colActR, bottom: area.top + hdrH}, theme.TextMuted, titleFont, dtVCenter|dtSingleLine|2)

	listTop := area.top + hdrH + 2
	listBottom := area.bottom - 4
	if len(snap.Models) == 0 {
		msg := "No models found for this backend."
		if snap.Scanning {
			msg = "Scanning backends and models..."
		}
		drawTextAt(hdc, msg, rect{left: area.left + 12, top: listTop, right: area.right - 12, bottom: listBottom}, theme.TextMuted, titleFont, dtCenter|dtVCenter|dtSingleLine|dtEndEllipsis)
		return
	}

	viewH := listBottom - listTop
	maxScroll := int32(len(snap.Models))*laRowH - viewH
	if maxScroll < 0 {
		maxScroll = 0
	}
	if localAIScroll > maxScroll {
		localAIScroll = maxScroll
	}
	if localAIScroll < 0 {
		localAIScroll = 0
	}
	rowRight := area.right - 2
	if maxScroll > 0 {
		rowRight = area.right - 9
	}

	for i, m := range snap.Models {
		y := listTop + int32(i)*laRowH - localAIScroll
		if y < listTop || y+laRowH > listBottom {
			continue
		}
		rr := rect{left: area.left + 2, top: y, right: rowRight, bottom: y + laRowH}
		isLoaded := snap.LoadedModel != nil && snap.LoadedModel.ModelKey == m.ModelKey && (snap.Status == localai.StatusRunning || snap.Status == localai.StatusStarting)
		rowID := fmt.Sprintf("row_%d", i)
		switch {
		case isLoaded:
			fillSolidRect(hdc, rr, theme.RowActive)
			fillSolidRect(hdc, rect{left: rr.left, top: rr.top + 6, right: rr.left + 3, bottom: rr.bottom - 6}, theme.Blue)
		case strings.HasPrefix(localAIHoverID, rowID):
			fillSolidRect(hdc, rr, theme.RowHover)
		case i%2 == 1:
			fillSolidRect(hdc, rr, theme.RowAlt)
		}
		drawRowDivider(hdc, area.left+12, rowRight-8, rr.bottom-1)

		nameCol := theme.TextBright
		if isLoaded {
			nameCol = theme.Blue
			drawStatusDot(hdc, rr.left+14, rr.top+16, 3, theme.Green)
			drawTextAt(hdc, m.DisplayName, rect{left: rr.left + 24, top: rr.top + 4, right: colModelR - 6, bottom: rr.top + 25}, nameCol, titleFont, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
		} else {
			drawTextAt(hdc, m.DisplayName, rect{left: rr.left + 14, top: rr.top + 4, right: colModelR - 6, bottom: rr.top + 25}, nameCol, titleFont, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
		}
		sub := m.ModelKey
		if m.Quant != "" && m.Arch != "" {
			sub = fmt.Sprintf("%s  •  %s  •  %s", m.ModelKey, m.Quant, m.Arch)
		} else if m.Quant != "" {
			sub = fmt.Sprintf("%s  •  %s", m.ModelKey, m.Quant)
		}
		drawTextAt(hdc, sub, rect{left: rr.left + 14, top: rr.top + 23, right: colModelR - 6, bottom: rr.bottom - 3}, theme.TextMuted, titleFont, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)

		cy := (rr.top + rr.bottom) / 2
		badgeR := rect{left: colParamC - 28, top: cy - 10, right: colParamC + 28, bottom: cy + 10}
		drawPill(hdc, badgeR, m.ParamsHint, theme.Text, theme.BadgeNeutralBg, theme.BorderStrong)

		drawTextAt(hdc, localai.FormatBytes(m.SizeBytes), rect{left: colSizeR - 80, top: rr.top, right: colSizeR, bottom: rr.bottom}, theme.Text, titleFont, dtVCenter|dtSingleLine|2)
		drawTextAt(hdc, m.MetaLabel, rect{left: colSizeR + 8, top: rr.top, right: colMetaR, bottom: rr.bottom}, theme.TextMuted, titleFont, dtVCenter|dtSingleLine|dtEndEllipsis|2)

		actID := fmt.Sprintf("row_%d_load", i)
		actR := rect{left: colActR - 86, top: cy - 13, right: colActR - 32, bottom: cy + 13}
		mCopy := m
		if isLoaded {
			addLocalAIButton(hdc, actID, actR, "Stop", false, false, true, titleFont)
			registerHit(actID, actR, func() { localAIMgr.StopServer() })
		} else {
			addLocalAIButton(hdc, actID, actR, "Load", false, false, false, titleFont)
			registerHit(actID, actR, func() {
				localAIView = laViewLogs
				if _, err := localAIMgr.LoadModel(mCopy); err != nil {
					invalidateLocalAI()
				}
			})
		}

		gearID := fmt.Sprintf("row_%d_cfg", i)
		gearR := rect{left: colActR - 26, top: cy - 13, right: colActR, bottom: cy + 13}
		addLocalAIButton(hdc, gearID, gearR, "\u2699", false, false, false, titleFont)
		registerHit(gearID, gearR, func() {
			cp := mCopy
			localAIConfigM = &cp
			localAIView = laViewModel
			invalidateLocalAI()
		})
	}
	drawTableScrollbar(hdc, area.right-2, listTop+2, listBottom-2, localAIScroll, maxScroll)
}

func paintLocalAILogs(hdc uintptr, area rect, snap localai.Snapshot) {
	hdrH := int32(30)
	drawTableCard(hdc, area, hdrH, theme.Terminal)
	drawTextAt(hdc, fmt.Sprintf("LOGS  (%d)", len(snap.Logs)), rect{left: area.left + 14, top: area.top, right: area.right - 110, bottom: area.top + hdrH}, theme.TextMuted, titleFont, dtLeft|dtVCenter|dtSingleLine)
	clrR := rect{left: area.right - 90, top: area.top + 4, right: area.right - 8, bottom: area.top + hdrH - 4}
	addLocalAIButton(hdc, "la_clear_logs", clrR, "Clear Logs", false, false, false, titleFont)
	registerHit("la_clear_logs", clrR, func() {
		localAILogScrl = 0
		localAIMgr.ClearLogs()
	})

	lineH := int32(19)
	pad := int32(14)
	logTop := area.top + hdrH + 6
	logBottom := area.bottom - 8
	viewH := logBottom - logTop
	totalH := int32(len(snap.Logs)) * lineH
	maxScroll := totalH - viewH
	if maxScroll < 0 {
		maxScroll = 0
	}
	if localAILogScrl > maxScroll {
		localAILogScrl = maxScroll
	}
	if localAILogScrl < 0 {
		localAILogScrl = 0
	}
	if len(snap.Logs) == 0 {
		drawTextAt(hdc, "No logs yet. Load a model or install llama.cpp to see live output.", rect{left: area.left + 12, top: logTop, right: area.right - 12, bottom: logBottom}, theme.TextMuted, consoleFont, dtCenter|dtVCenter|dtSingleLine|dtEndEllipsis)
		return
	}
	startY := logTop - localAILogScrl
	if maxScroll > 0 && localAILogScrl == 0 {
		startY = logBottom - totalH
	}
	rightPad := area.right - pad
	if maxScroll > 0 {
		rightPad = area.right - 14
	}
	for _, line := range snap.Logs {
		if startY+lineH >= logTop && startY <= logBottom {
			drawTextAt(hdc, line, rect{left: area.left + pad, top: startY, right: rightPad, bottom: startY + lineH}, lineColor(line), consoleFont, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
		}
		startY += lineH
	}
	thumbPos := localAILogScrl
	if thumbPos == 0 && maxScroll > 0 {
		thumbPos = maxScroll
	}
	drawTableScrollbar(hdc, area.right-2, logTop, logBottom, thumbPos, maxScroll)
}

func drawKVStepperRow(hdc uintptr, y int32, area rect, idBase, label, value string, onDec, onInc func()) {
	r := rect{left: area.left + 18, top: y, right: area.right - 18, bottom: y + 36}
	drawTextAt(hdc, label, rect{left: r.left, top: r.top, right: r.right - 220, bottom: r.bottom}, theme.Text, titleFont, dtLeft|dtVCenter|dtSingleLine)
	decR := rect{left: r.right - 180, top: r.top + 4, right: r.right - 148, bottom: r.bottom - 4}
	valR := rect{left: r.right - 142, top: r.top + 4, right: r.right - 40, bottom: r.bottom - 4}
	incR := rect{left: r.right - 34, top: r.top + 4, right: r.right, bottom: r.bottom - 4}
	addLocalAIButton(hdc, idBase+"_dec", decR, "-", false, false, false, titleFont)
	drawRoundBox(hdc, valR, 6, theme.Input, theme.Border)
	drawTextAt(hdc, value, valR, theme.TextBright, titleFont, dtCenter|dtVCenter|dtSingleLine)
	addLocalAIButton(hdc, idBase+"_inc", incR, "+", false, false, false, titleFont)
	registerHit(idBase+"_dec", decR, onDec)
	registerHit(idBase+"_inc", incR, onInc)
}

func drawKVToggleRow(hdc uintptr, y int32, area rect, idBase, label string, on bool, onFlip func()) {
	r := rect{left: area.left + 18, top: y, right: area.right - 18, bottom: y + 36}
	drawTextAt(hdc, label, rect{left: r.left, top: r.top, right: r.right - 80, bottom: r.bottom}, theme.Text, titleFont, dtLeft|dtVCenter|dtSingleLine)
	btnR := rect{left: r.right - 72, top: r.top + 4, right: r.right, bottom: r.bottom - 4}
	txt := "OFF"
	if on {
		txt = "ON"
	}
	addLocalAIButton(hdc, idBase, btnR, txt, false, on, false, titleFont)
	registerHit(idBase, btnR, onFlip)
}

func nextKVCache(cur string, dir int) string {
	opts := []string{"f16", "q8_0", "q4_0"}
	idx := 0
	for i, o := range opts {
		if o == cur {
			idx = i
			break
		}
	}
	idx = (idx + dir + len(opts)) % len(opts)
	return opts[idx]
}

func paintLocalAIServerSettings(hdc uintptr, hwnd uintptr, area rect, snap localai.Snapshot) {
	hdrH := int32(48)
	drawTableCard(hdc, area, hdrH, theme.Popup)
	backR := rect{left: area.left + 14, top: area.top + 11, right: area.left + 84, bottom: area.top + 37}
	addLocalAIButton(hdc, "srv_back", backR, "← Back", false, false, false, titleFont)
	registerHit("srv_back", backR, func() { localAIView = laViewModels; invalidateLocalAI() })
	drawTextAt(hdc, "Server Settings", rect{left: area.left + 98, top: area.top + 11, right: area.right - 16, bottom: area.top + 37}, theme.TextBright, startFont, dtLeft|dtVCenter|dtSingleLine)

	y := area.top + 58
	drawKVStepperRow(hdc, y, area, "srv_port", "Server Port (LM Studio / llama.cpp)", fmt.Sprintf("%d", snap.Config.Port),
		func() {
			localAIMgr.UpdateConfig(func(c *localai.Config) {
				if c.Port > 1024 {
					c.Port--
				}
			})
		},
		func() {
			localAIMgr.UpdateConfig(func(c *localai.Config) {
				if c.Port < 65535 {
					c.Port++
				}
			})
		})
	y += 40
	drawRowDivider(hdc, area.left+18, area.right-18, y)
	y += 6
	drawKVStepperRow(hdc, y, area, "srv_oport", "Ollama Port", fmt.Sprintf("%d", snap.Config.OllamaPort),
		func() {
			localAIMgr.UpdateConfig(func(c *localai.Config) {
				if c.OllamaPort > 1024 {
					c.OllamaPort--
				}
			})
		},
		func() {
			localAIMgr.UpdateConfig(func(c *localai.Config) {
				if c.OllamaPort < 65535 {
					c.OllamaPort++
				}
			})
		})
	y += 40
	drawRowDivider(hdc, area.left+18, area.right-18, y)
	y += 6
	drawKVToggleRow(hdc, y, area, "srv_lan", "Serve on LAN (0.0.0.0)", snap.Config.ServeLAN,
		func() { localAIMgr.UpdateConfig(func(c *localai.Config) { c.ServeLAN = !c.ServeLAN }) })
	y += 40
	drawRowDivider(hdc, area.left+18, area.right-18, y)
	y += 6
	drawKVToggleRow(hdc, y, area, "srv_cors", "Enable CORS (LM Studio)", snap.Config.EnableCORS,
		func() { localAIMgr.UpdateConfig(func(c *localai.Config) { c.EnableCORS = !c.EnableCORS }) })
	y += 44
	drawRowDivider(hdc, area.left+18, area.right-18, y)
	y += 10
	drawTextAt(hdc, "llama-server.exe: "+snap.Config.LlamaServerPath, rect{left: area.left + 18, top: y, right: area.right - 122, bottom: y + 32}, theme.TextMuted, titleFont, dtLeft|dtVCenter|dtSingleLine|dtPathEllipsis)
	pBtn := rect{left: area.right - 110, top: y + 2, right: area.right - 18, bottom: y + 30}
	addLocalAIButton(hdc, "srv_lpath", pBtn, "Browse...", false, false, false, titleFont)
	registerHit("srv_lpath", pBtn, func() {
		if p := browseExeFile(hwnd, "Select llama-server.exe"); p != "" {
			localAIMgr.UpdateConfig(func(c *localai.Config) { c.LlamaServerPath = p })
			localAIMgr.RefreshAll()
		}
	})
	y += 42
	drawTextAt(hdc, "Models dir: "+snap.Config.ModelsDir, rect{left: area.left + 18, top: y, right: area.right - 122, bottom: y + 32}, theme.TextMuted, titleFont, dtLeft|dtVCenter|dtSingleLine|dtPathEllipsis)
	dBtn := rect{left: area.right - 110, top: y + 2, right: area.right - 18, bottom: y + 30}
	addLocalAIButton(hdc, "srv_mdir", dBtn, "Browse...", false, false, false, titleFont)
	registerHit("srv_mdir", dBtn, func() {
		if dir := browseFolder(hwnd, "Select your GGUF models folder"); dir != "" {
			localAIMgr.UpdateConfig(func(c *localai.Config) { c.ModelsDir = dir })
			localAIMgr.RefreshAll()
		}
	})
}

func paintLocalAIModelConfig(hdc uintptr, area rect, snap localai.Snapshot) {
	if localAIConfigM == nil {
		paintLocalAIModels(hdc, area, snap)
		return
	}
	m := *localAIConfigM
	hdrH := int32(48)
	drawTableCard(hdc, area, hdrH, theme.Popup)

	backR := rect{left: area.left + 14, top: area.top + 11, right: area.left + 84, bottom: area.top + 37}
	addLocalAIButton(hdc, "mc_back", backR, "← Back", false, false, false, titleFont)
	registerHit("mc_back", backR, func() { localAIView = laViewModels; localAIConfigM = nil; invalidateLocalAI() })
	drawTextAt(hdc, fmt.Sprintf("%s  •  %s  •  %s", m.DisplayName, snap.Config.Backend.Label(), localai.FormatBytes(m.SizeBytes)), rect{left: area.left + 98, top: area.top + 11, right: area.right - 140, bottom: area.top + 37}, theme.TextBright, titleFont, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)

	loadR := rect{left: area.right - 128, top: area.top + 10, right: area.right - 14, bottom: area.top + 38}
	addLocalAIButton(hdc, "mc_load", loadR, "Load Model", false, true, false, titleFont)
	registerHit("mc_load", loadR, func() {
		localAIView = laViewLogs
		_, _ = localAIMgr.LoadModel(m)
		invalidateLocalAI()
	})

	y := area.top + 56
	switch snap.Config.Backend {
	case localai.BackendOllama:
		drawTextAt(hdc, fmt.Sprintf("Ollama will serve '%s' at http://127.0.0.1:%d/v1/chat/completions", m.ModelKey, snap.Config.OllamaPort), rect{left: area.left + 20, top: y, right: area.right - 20, bottom: y + 40}, theme.TextMuted, titleFont, dtLeft|dtVCenter|dtSingleLine)
	case localai.BackendLMStudio:
		maxC := m.MaxCtx
		if maxC < 4096 {
			maxC = 4096
		}
		drawKVStepperRow(hdc, y, area, "mc_ctx", "Context Length", fmt.Sprintf("%d", snap.Config.CtxSize),
			func() {
				localAIMgr.UpdateConfig(func(c *localai.Config) {
					if c.CtxSize > 1024 {
						c.CtxSize -= 1024
					}
				})
			},
			func() {
				localAIMgr.UpdateConfig(func(c *localai.Config) {
					if c.CtxSize+1024 <= maxC {
						c.CtxSize += 1024
					}
				})
			})
		y += 44
		gpuLbl := fmt.Sprintf("%.0f%%", snap.Config.LmsGPURatio*100)
		if snap.Config.LmsGPURatio <= 0.01 {
			gpuLbl = "off"
		} else if snap.Config.LmsGPURatio >= 0.99 {
			gpuLbl = "max"
		}
		drawKVStepperRow(hdc, y, area, "mc_gpu", "GPU Offload", gpuLbl,
			func() {
				localAIMgr.UpdateConfig(func(c *localai.Config) {
					c.LmsGPURatio -= 0.1
					if c.LmsGPURatio < 0 {
						c.LmsGPURatio = 0
					}
				})
			},
			func() {
				localAIMgr.UpdateConfig(func(c *localai.Config) {
					c.LmsGPURatio += 0.1
					if c.LmsGPURatio > 1 {
						c.LmsGPURatio = 1
					}
				})
			})
	case localai.BackendLlamaCpp:
		drawKVStepperRow(hdc, y, area, "mc_ctx", "Context Length (-c)", fmt.Sprintf("%d", snap.Config.CtxSize),
			func() {
				localAIMgr.UpdateConfig(func(c *localai.Config) {
					if c.CtxSize > 1024 {
						c.CtxSize -= 1024
					}
				})
			},
			func() {
				localAIMgr.UpdateConfig(func(c *localai.Config) {
					if c.CtxSize < 65536 {
						c.CtxSize += 1024
					}
				})
			})
		y += 36
		drawKVStepperRow(hdc, y, area, "mc_ngl", "GPU Offload Layers (-ngl)", fmt.Sprintf("%d", snap.Config.GPULayers),
			func() {
				localAIMgr.UpdateConfig(func(c *localai.Config) {
					if c.GPULayers > 0 {
						c.GPULayers -= 2
					}
				})
			},
			func() {
				localAIMgr.UpdateConfig(func(c *localai.Config) {
					if c.GPULayers < 99 {
						c.GPULayers += 2
					}
				})
			})
		y += 36
		drawKVStepperRow(hdc, y, area, "mc_thr", "CPU Threads (-t)", fmt.Sprintf("%d", snap.Config.CPUThreads),
			func() {
				localAIMgr.UpdateConfig(func(c *localai.Config) {
					if c.CPUThreads > 1 {
						c.CPUThreads--
					}
				})
			},
			func() {
				localAIMgr.UpdateConfig(func(c *localai.Config) {
					if c.CPUThreads < 64 {
						c.CPUThreads++
					}
				})
			})
		y += 36
		drawKVStepperRow(hdc, y, area, "mc_b", "Batch Size (-b)", fmt.Sprintf("%d", snap.Config.BatchSize),
			func() {
				localAIMgr.UpdateConfig(func(c *localai.Config) {
					if c.BatchSize > 256 {
						c.BatchSize -= 256
					}
				})
			},
			func() {
				localAIMgr.UpdateConfig(func(c *localai.Config) {
					if c.BatchSize < 8192 {
						c.BatchSize += 256
					}
				})
			})
		y += 36
		drawKVStepperRow(hdc, y, area, "mc_ub", "UBatch Size (-ub)", fmt.Sprintf("%d", snap.Config.UBatchSize),
			func() {
				localAIMgr.UpdateConfig(func(c *localai.Config) {
					if c.UBatchSize > 128 {
						c.UBatchSize -= 128
					}
				})
			},
			func() {
				localAIMgr.UpdateConfig(func(c *localai.Config) {
					if c.UBatchSize < 2048 {
						c.UBatchSize += 128
					}
				})
			})
		y += 36
		drawKVToggleRow(hdc, y, area, "mc_fa", "Flash Attention (-fa on)", snap.Config.FlashAttn,
			func() { localAIMgr.UpdateConfig(func(c *localai.Config) { c.FlashAttn = !c.FlashAttn }) })
		y += 36
		drawKVToggleRow(hdc, y, area, "mc_mlock", "Lock in RAM (--mlock)", snap.Config.MLock,
			func() { localAIMgr.UpdateConfig(func(c *localai.Config) { c.MLock = !c.MLock }) })
		y += 36
		drawKVToggleRow(hdc, y, area, "mc_mmap", "Memory Map (mmap)", snap.Config.MMap,
			func() { localAIMgr.UpdateConfig(func(c *localai.Config) { c.MMap = !c.MMap }) })
		y += 36
		drawKVStepperRow(hdc, y, area, "mc_kvk", "KV Cache Type K", snap.Config.KVCacheK,
			func() { localAIMgr.UpdateConfig(func(c *localai.Config) { c.KVCacheK = nextKVCache(c.KVCacheK, -1) }) },
			func() { localAIMgr.UpdateConfig(func(c *localai.Config) { c.KVCacheK = nextKVCache(c.KVCacheK, 1) }) })
		y += 36
		drawKVStepperRow(hdc, y, area, "mc_kvv", "KV Cache Type V", snap.Config.KVCacheV,
			func() { localAIMgr.UpdateConfig(func(c *localai.Config) { c.KVCacheV = nextKVCache(c.KVCacheV, -1) }) },
			func() { localAIMgr.UpdateConfig(func(c *localai.Config) { c.KVCacheV = nextKVCache(c.KVCacheV, 1) }) })
	}
}

func invalidateLocalAI() {
	if localAIHwnd != 0 {
		procInvalidateRect.Call(localAIHwnd, 0, 0)
	}
}

func localAIProc(hwnd uintptr, message uint32, wParam, lParam uintptr) uintptr {
	switch message {
	case wmCtlColorEdit:
		if ngrokTokenEditHwnd != 0 && lParam == ngrokTokenEditHwnd {
			procSetBkColor.Call(wParam, uintptr(theme.Terminal))
			procSetTextColor.Call(wParam, uintptr(theme.TextBright))
			return terminalBrush
		}

	case wmAppLocalAIChange:
		invalidateLocalAI()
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

	case wmGetMinMaxInfo:
		mmi := (*minMaxInfo)(unsafe.Pointer(lParam))
		mmi.ptMinTrackSize.x = localAIMinW
		mmi.ptMinTrackSize.y = localAIMinH
		return 0

	case wmMouseWheel:
		delta := int16((wParam >> 16) & 0xFFFF)
		step := int32(36)
		if delta > 0 {
			step = -step
		}
		if localAIView == laViewLogs {
			localAILogScrl += step
		} else if localAIView == laViewNgrok {
			ngrokLogScrl += step
		} else if localAIView == laViewRouter {
			var cr rect
			procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr)))
			contentBot := cr.bottom - laFooterH - 6
			modTop := int32(laContentTop + 96 + 12)
			modH := (contentBot - modTop) * 46 / 100
			if modH < 110 {
				modH = 110
			}
			pt := point{x: lowWord(lParam), y: highWord(lParam)}
			procScreenToClient.Call(hwnd, uintptr(unsafe.Pointer(&pt)))
			if pt.y < modTop+modH {
				routerModScrl += step
			} else {
				routerLogScrl += step
			}
		} else if localAIView == laViewModels {
			localAIScroll += step
		}
		invalidateLocalAI()
		return 0

	case wmMouseMove:
		if !localAITracking {
			tme := trackMouseEventStruct{cbSize: uint32(unsafe.Sizeof(trackMouseEventStruct{})), dwFlags: tmeLeave, hwndTrack: hwnd}
			procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tme)))
			localAITracking = true
		}
		x, y := lowWord(lParam), highWord(lParam)
		hover := ""
		for i := len(localAIHits) - 1; i >= 0; i-- {
			if inRect(localAIHits[i].r, x, y) {
				hover = localAIHits[i].id
				break
			}
		}
		if hover != localAIHoverID {
			localAIHoverID = hover
			invalidateLocalAI()
		}
		return 0

	case wmMouseLeave:
		localAITracking = false
		if localAIHoverID != "" {
			localAIHoverID = ""
			invalidateLocalAI()
		}
		return 0

	case wmLButtonUp:
		x, y := lowWord(lParam), highWord(lParam)
		for i := len(localAIHits) - 1; i >= 0; i-- {
			if inRect(localAIHits[i].r, x, y) {
				localAIHits[i].onClick()
				return 0
			}
		}
		return 0

	case wmKeyDown:
		if wParam == vkEscape {
			if localAIView == laViewModel {
				localAIView = laViewModels
				localAIConfigM = nil
				invalidateLocalAI()
				return 0
			}
			closeToolsPopups(mainHwnd)
			return 0
		}

	case wmEraseBkgnd:
		return 1

	case wmPaint:
		paintLocalAI(hwnd)
		return 0

	case wmSize:
		invalidateLocalAI()

	case wmDestroy:
		ngrokTokenEditHwnd = 0
		localAIHwnd = 0
		localAIHoverID = ""
		localAITracking = false
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(message), wParam, lParam)
	return ret
}
