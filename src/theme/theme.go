package theme

// RGB converts 8-bit R, G, B values into a Win32 COLORREF (BGR).
func RGB(r, g, b byte) uint32 {
	return uint32(r) | uint32(g)<<8 | uint32(b)<<16
}

// Exact warm charcoal-olive dark theme matching Editor (src/app/theme.rs).
var (
	TitleBar       = RGB(30, 30, 26)    // BG_TITLE_BAR
	Body           = RGB(41, 41, 36)    // BG_EDITOR
	Terminal       = RGB(32, 32, 28)    // BG_TERMINAL
	Popup          = RGB(36, 36, 31)    // BG_POPUP
	Input          = RGB(42, 42, 37)    // BG_INPUT
	Border         = RGB(49, 49, 43)    // BORDER
	BorderStrong   = RGB(66, 66, 58)    // BORDER_STRONG
	BtnHover       = RGB(48, 48, 42)    // BG_HOVER
	CloseHover     = RGB(196, 43, 28)   // ACCENT_CLOSE_HOVER
	Text           = RGB(212, 212, 206) // TEXT_PRIMARY
	TextBright     = RGB(236, 236, 230) // TEXT_BRIGHT
	TextMuted      = RGB(138, 138, 130) // TEXT_MUTED
	White          = RGB(255, 255, 255)
	Blue           = RGB(56, 152, 218) // ACCENT_BLUE
	BlueHover      = RGB(72, 166, 230)
	BluePress      = RGB(44, 130, 192)
	Green          = RGB(106, 185, 114) // ACCENT_GREEN
	Yellow         = RGB(225, 192, 92)  // ACCENT_YELLOW
	Red            = RGB(224, 96, 86)   // ACCENT_RED
	ToggleOffBg    = RGB(63, 63, 54)
	ToggleOffDot   = RGB(176, 176, 168)
	TableHeader    = RGB(31, 31, 27)
	RowAlt         = RGB(40, 40, 35)
	RowActive      = RGB(42, 52, 46)
	RowHover       = RGB(48, 48, 42)
	Divider        = RGB(46, 46, 40)
	ScrollbarThumb = RGB(76, 76, 66)
	BadgeNeutralBg = RGB(48, 48, 42)
	BadgeGreenBg   = RGB(36, 56, 40)
	BadgeYellowBg  = RGB(58, 52, 32)
	BadgeRedBg     = RGB(64, 38, 36)
	BadgeBlueBg    = RGB(32, 50, 64)
)
