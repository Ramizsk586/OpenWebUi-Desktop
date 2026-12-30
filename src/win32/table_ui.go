package win32

import (
	"openwebui-desktop/src/theme"
)

// drawTableCard paints a rounded surface card with a recessed header bar and bottom hairline.
func drawTableCard(hdc uintptr, area rect, hdrH int32, bg uint32) {
	drawRoundBox(hdc, area, 10, bg, theme.Border)
	// Keep header flush inside the card border so the outer radius stays crisp.
	fillSolidRect(hdc, rect{left: area.left + 8, top: area.top + 1, right: area.right - 8, bottom: area.top + hdrH}, theme.TableHeader)
	fillSolidRect(hdc, rect{left: area.left + 1, top: area.top + 8, right: area.right - 1, bottom: area.top + hdrH}, theme.TableHeader)
	fillSolidRect(hdc, rect{left: area.left + 1, top: area.top + hdrH, right: area.right - 1, bottom: area.top + hdrH + 1}, theme.Border)
}

// drawRowDivider paints a subtle hairline separator between table rows.
func drawRowDivider(hdc uintptr, left, right, y int32) {
	fillSolidRect(hdc, rect{left: left, top: y, right: right, bottom: y + 1}, theme.Divider)
}

// drawStatusDot paints a crisp solid status indicator dot centered at (cx, cy).
func drawStatusDot(hdc uintptr, cx, cy, r int32, color uint32) {
	b, _, _ := procCreateSolidBrush.Call(uintptr(color))
	p, _, _ := procCreatePen.Call(psSolid, 1, uintptr(color))
	ob, _, _ := procSelectObject.Call(hdc, b)
	op, _, _ := procSelectObject.Call(hdc, p)
	procEllipse.Call(hdc, uintptr(cx-r), uintptr(cy-r), uintptr(cx+r), uintptr(cy+r))
	procSelectObject.Call(hdc, ob)
	procSelectObject.Call(hdc, op)
	procDeleteObject.Call(b)
	procDeleteObject.Call(p)
}

// drawPill paints a compact rounded badge pill with centered label text.
func drawPill(hdc uintptr, r rect, label string, fg, bg, border uint32) {
	drawRoundBox(hdc, r, 5, bg, border)
	drawTextAt(hdc, label, r, fg, titleFont, dtCenter|dtVCenter|dtSingleLine|dtEndEllipsis)
}

// drawTableScrollbar draws a slim pill scrollbar on the right edge when content overflows.
func drawTableScrollbar(hdc uintptr, rightEdge, top, bot, scroll, maxScroll int32) {
	if maxScroll <= 0 || bot-top < 24 {
		return
	}
	trackH := bot - top
	totalH := trackH + maxScroll
	thumbH := (trackH * trackH) / totalH
	if thumbH < 22 {
		thumbH = 22
	}
	if thumbH > trackH {
		thumbH = trackH
	}
	usable := trackH - thumbH
	thumbTop := top
	if usable > 0 {
		thumbTop = top + (scroll*usable)/maxScroll
	}
	thumbR := rect{left: rightEdge - 5, top: thumbTop, right: rightEdge - 1, bottom: thumbTop + thumbH}
	drawRoundBox(hdc, thumbR, 2, theme.ScrollbarThumb, theme.ScrollbarThumb)
}
