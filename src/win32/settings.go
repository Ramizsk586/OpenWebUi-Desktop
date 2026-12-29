package win32

import (
	"syscall"
	"unsafe"

	"openwebui-desktop/src/config"
	"openwebui-desktop/src/theme"
)

var (
	settingsOpen bool
	hoverSetting = -1

	settingItems = []struct {
		label string
		get   func(*config.AppSettings) bool
		flip  func(*config.AppSettings)
	}{
		{"Limit CPU / PyTorch threads", func(s *config.AppSettings) bool { return s.LowRamThreads }, func(s *config.AppSettings) { s.LowRamThreads = !s.LowRamThreads }},
		{"Disable local embedding (No RAG)", func(s *config.AppSettings) bool { return s.DisableLocalEmbed }, func(s *config.AppSettings) { s.DisableLocalEmbed = !s.DisableLocalEmbed }},
		{"Disable RAG Web Search", func(s *config.AppSettings) bool { return s.DisableWebSearch }, func(s *config.AppSettings) { s.DisableWebSearch = !s.DisableWebSearch }},
		{"Disable Image Generation", func(s *config.AppSettings) bool { return s.DisableImageGen }, func(s *config.AppSettings) { s.DisableImageGen = !s.DisableImageGen }},
		{"Disable Community Sharing", func(s *config.AppSettings) bool { return s.DisableCommunity }, func(s *config.AppSettings) { s.DisableCommunity = !s.DisableCommunity }},
		{"Disable Evaluation Arena Models", func(s *config.AppSettings) bool { return s.DisableArena }, func(s *config.AppSettings) { s.DisableArena = !s.DisableArena }},
		{"Auto-start server on launch", func(s *config.AppSettings) bool { return s.AutoStart }, func(s *config.AppSettings) { s.AutoStart = !s.AutoStart }},
		{"Minimize to system tray on close", func(s *config.AppSettings) bool { return s.MinimizeToTray }, func(s *config.AppSettings) { s.MinimizeToTray = !s.MinimizeToTray }},
	}
)

func settingsCardRect(clientW, clientH int32) rect {
	const cardW, cardH = int32(420), int32(430)
	bodyH := clientH - titleBarHeight
	cx := clientW / 2
	cy := titleBarHeight + bodyH/2
	return rect{left: cx - cardW/2, top: cy - cardH/2, right: cx + cardW/2, bottom: cy + cardH/2}
}

func settingsRowRect(card rect, idx int) rect {
	top := card.top + 54 + int32(idx)*44
	return rect{left: card.left + 12, top: top, right: card.right - 12, bottom: top + 40}
}

func settingsCloseRect(card rect) rect {
	return rect{left: card.right - 40, top: card.top + 10, right: card.right - 12, bottom: card.top + 38}
}

func toggleSettingsOverlay(hwnd uintptr) {
	settingsOpen = !settingsOpen
	hoverSetting = -1
	invalidateAll(hwnd)
}

func drawSettingsOverlay(hdc uintptr, w, h int32) {
	card := settingsCardRect(w, h)

	cBrush, _, _ := procCreateSolidBrush.Call(uintptr(theme.Popup))
	cPen, _, _ := procCreatePen.Call(psSolid, 1, uintptr(theme.BorderStrong))
	oldB, _, _ := procSelectObject.Call(hdc, cBrush)
	oldP, _, _ := procSelectObject.Call(hdc, cPen)
	procRoundRect.Call(hdc, uintptr(card.left), uintptr(card.top), uintptr(card.right), uintptr(card.bottom), 14, 14)
	procSelectObject.Call(hdc, oldB)
	procSelectObject.Call(hdc, oldP)
	procDeleteObject.Call(cBrush)
	procDeleteObject.Call(cPen)

	procSetBkMode.Call(hdc, transparentBk)
	procSetTextColor.Call(hdc, uintptr(theme.TextBright))
	hdrRect := rect{left: card.left + 20, top: card.top + 10, right: card.right - 46, bottom: card.top + 42}
	if startFont != 0 {
		oldF, _, _ := procSelectObject.Call(hdc, startFont)
		hdrTxt, _ := syscall.UTF16PtrFromString("Low-RAM Settings")
		procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(hdrTxt)), ^uintptr(0), uintptr(unsafe.Pointer(&hdrRect)), dtLeft|dtVCenter|dtSingleLine)
		procSelectObject.Call(hdc, oldF)
	}

	cr := settingsCloseRect(card)
	closeColor := theme.TextMuted
	if hoverSetting == -2 {
		fillSolidRect(hdc, cr, theme.BtnHover)
		closeColor = theme.White
	}
	cx := (cr.left + cr.right) / 2
	cy := (cr.top + cr.bottom) / 2
	cp, _, _ := procCreatePen.Call(psSolid, 1, uintptr(closeColor))
	oldCP, _, _ := procSelectObject.Call(hdc, cp)
	drawLine(hdc, cx-4, cy-4, cx+4, cy+4)
	drawLine(hdc, cx-4, cy+4, cx+4, cy-4)
	procSelectObject.Call(hdc, oldCP)
	procDeleteObject.Call(cp)

	fillSolidRect(hdc, rect{left: card.left + 14, top: card.top + 46, right: card.right - 14, bottom: card.top + 47}, theme.Border)

	s := config.GetSettings()
	oldFont, _, _ := procSelectObject.Call(hdc, titleFont)
	for i, item := range settingItems {
		rr := settingsRowRect(card, i)
		if hoverSetting == i {
			hBrush, _, _ := procCreateSolidBrush.Call(uintptr(theme.BtnHover))
			hPen, _, _ := procCreatePen.Call(psSolid, 1, uintptr(theme.BtnHover))
			ob, _, _ := procSelectObject.Call(hdc, hBrush)
			op, _, _ := procSelectObject.Call(hdc, hPen)
			procRoundRect.Call(hdc, uintptr(rr.left), uintptr(rr.top), uintptr(rr.right), uintptr(rr.bottom), 8, 8)
			procSelectObject.Call(hdc, ob)
			procSelectObject.Call(hdc, op)
			procDeleteObject.Call(hBrush)
			procDeleteObject.Call(hPen)
		}

		procSetTextColor.Call(hdc, uintptr(theme.Text))
		lblRect := rect{left: rr.left + 10, top: rr.top, right: rr.right - 56, bottom: rr.bottom}
		lblPtr, _ := syscall.UTF16PtrFromString(item.label)
		procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(lblPtr)), ^uintptr(0), uintptr(unsafe.Pointer(&lblRect)), dtLeft|dtVCenter|dtSingleLine)

		on := item.get(&s)
		tx := rr.right - 48
		ty := (rr.top+rr.bottom)/2 - 11
		trackColor := theme.ToggleOffBg
		thumbColor := theme.ToggleOffDot
		thumbX := tx + 3
		if on {
			trackColor = theme.Blue
			thumbColor = theme.White
			thumbX = tx + 21
		}
		tb, _, _ := procCreateSolidBrush.Call(uintptr(trackColor))
		tp, _, _ := procCreatePen.Call(psSolid, 1, uintptr(trackColor))
		ob, _, _ := procSelectObject.Call(hdc, tb)
		op, _, _ := procSelectObject.Call(hdc, tp)
		procRoundRect.Call(hdc, uintptr(tx), uintptr(ty), uintptr(tx+40), uintptr(ty+22), 22, 22)
		procSelectObject.Call(hdc, ob)
		procSelectObject.Call(hdc, op)
		procDeleteObject.Call(tb)
		procDeleteObject.Call(tp)

		thb, _, _ := procCreateSolidBrush.Call(uintptr(thumbColor))
		thp, _, _ := procCreatePen.Call(psSolid, 1, uintptr(thumbColor))
		ob, _, _ = procSelectObject.Call(hdc, thb)
		op, _, _ = procSelectObject.Call(hdc, thp)
		procEllipse.Call(hdc, uintptr(thumbX), uintptr(ty+3), uintptr(thumbX+16), uintptr(ty+19))
		procSelectObject.Call(hdc, ob)
		procSelectObject.Call(hdc, op)
		procDeleteObject.Call(thb)
		procDeleteObject.Call(thp)
	}
	procSelectObject.Call(hdc, oldFont)
}
