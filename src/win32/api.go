package win32

import "syscall"

const (
	wsOverlappedWindow = 0x00CF0000
	wsChild            = 0x40000000
	wsVisible          = 0x10000000

	esMultiline   = 0x0004
	esAutoHScroll = 0x0080
	esAutoVScroll = 0x0040
	esPassword    = 0x0020
	esReadOnly    = 0x0800

	swHide          = 0
	swShowNormal    = 1
	swShowMinimized = 2
	swShowMaximized = 3
	swShow          = 5
	swMinimize      = 6
	swRestore       = 9

	swpNoSize     = 0x0001
	swpNoMove     = 0x0002
	swpNoActivate = 0x0010

	wpfRestoreToMaximized = 0x0002

	wmNull           = 0x0000
	wmDestroy        = 0x0002
	wmSize           = 0x0005
	wmSetRedraw      = 0x000B
	wmPaint          = 0x000F
	wmClose          = 0x0010
	wmEraseBkgnd     = 0x0014
	wmGetMinMaxInfo  = 0x0024
	wmSetFont        = 0x0030
	wmNCCalcSize     = 0x0083
	wmNCHitTest      = 0x0084
	wmKeyDown        = 0x0100
	wmCtlColorEdit   = 0x0133
	wmCtlColorStatic = 0x0138
	wmMouseMove      = 0x0200
	wmLButtonDown    = 0x0201
	wmLButtonUp      = 0x0202
	wmExitSizeMove   = 0x0232
	wmMouseLeave     = 0x02A3
	wmApp            = 0x8000
	wmAppLog         = wmApp + 1
	wmAppServerReady = wmApp + 2
	wmAppShowMenu    = wmApp + 3
	wmAppURLChanged  = wmApp + 4
	wmAppDetectDone  = wmApp + 6
	wmAppStopServer  = wmApp + 7
	wmAppKillServer  = wmApp + 8
	wmAppRestart     = wmApp + 9
	wmAppToggleLog   = wmApp + 11
	wmAppTray        = wmApp + 13
	wmAppQuickMenu   = wmApp + 15
	wmAppOpenLocalAI = wmApp + 16
	wmAppOpenNgrok   = wmApp + 17
	wmAppOpenServer  = wmApp + 19

	emSetSel        = 0x00B1
	emReplaceSel    = 0x00C2
	emScrollCaret   = 0x00B7
	emSetLimitText  = 0x00C5
	emSetBkgndColor = 0x0443
	emSetCharFormat = 0x0444
	scfSelection    = 0x0001
	cfmColor        = 0x40000000

	sizeRestored  = 0
	sizeMaximized = 2

	htClient      = 1
	htCaption     = 2
	htLeft        = 10
	htRight       = 11
	htTop         = 12
	htTopLeft     = 13
	htTopRight    = 14
	htBottom      = 15
	htBottomLeft  = 16
	htBottomRight = 17

	idcArrow     = 32512
	cwUseDefault = 0x80000000

	monitorDefaultToNull    = 0
	monitorDefaultToNearest = 2

	tmeLeave = 0x00000002
	psSolid  = 0

	dtLeft         = 0x00000000
	dtCenter       = 0x00000001
	dtVCenter      = 0x00000004
	dtSingleLine   = 0x00000020
	dtCalcRect     = 0x00000400
	dtNoPrefix     = 0x00000800
	dtPathEllipsis = 0x00004000
	dtEndEllipsis  = 0x00008000

	srccopy = 0x00CC0020

	transparentBk = 1
	fwNormal      = 400
	fwMedium      = 500

	vkF        = 0x46
	vkN        = 0x4E
	vkNumpad0  = 0x60
	vkAdd      = 0x6B
	vkSubtract = 0x6D
	vkF5       = 0x74
	vkOem3     = 0xC0
	vkEscape   = 0x1B
	vkControl  = 0x11
	vkF12      = 0x7B
	vkOemPlus  = 0xBB
	vkOemMinus = 0xBD

	keyeventfKeyUp = 0x0002

	menuIDTrayOpen = 1003
	menuIDTrayStop = 1004
	menuIDTrayExit = 1005
	tpmRightButton = 0x0002
	tpmReturnCmd   = 0x0100
	mfString       = 0x0000
	mfSeparator    = 0x0800

	nimAdd          = 0x00000000
	nimDelete       = 0x00000002
	nifMessage      = 0x00000001
	nifIcon         = 0x00000002
	nifTip          = 0x00000004
	wmRButtonUp     = 0x0205
	wmLButtonDblClk = 0x0203

	bifReturnOnlyFSDirs = 0x00000001
	bifNewDialogStyle   = 0x00000040

	errorAlreadyExists = 183

	dpiAwarenessContextPerMonitorAwareV2 = ^uintptr(3)
	dwmwaWindowCornerPreference          = 33
	dwmwcRound                           = 2

	titleBarHeight  = 34
	captionBtnW     = 46
	resizeBorder    = 6
	consolePad      = 10
	defaultWidth    = 1024
	defaultHeight   = 720
	minTrackWidth   = 360
	minTrackHeight  = 260
	startBtnW       = 160
	startBtnH       = 44
	settingsBtnSize = 34
	settingsBtnPad  = 14

	btnNone     = 0
	btnMin      = 1
	btnMax      = 2
	btnClose    = 3
	btnStart    = 4
	btnSettings = 5
	btnBrowse   = 6
	btnInstall  = 7
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	dwmapi   = syscall.NewLazyDLL("dwmapi.dll")
	msftedit = syscall.NewLazyDLL("msftedit.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	ole32    = syscall.NewLazyDLL("ole32.dll")

	procGetModuleHandleW              = kernel32.NewProc("GetModuleHandleW")
	procRegisterClassExW              = user32.NewProc("RegisterClassExW")
	procCreateWindowExW               = user32.NewProc("CreateWindowExW")
	procDestroyWindow                 = user32.NewProc("DestroyWindow")
	procShowWindow                    = user32.NewProc("ShowWindow")
	procIsWindowVisible               = user32.NewProc("IsWindowVisible")
	procUpdateWindow                  = user32.NewProc("UpdateWindow")
	procGetMessageW                   = user32.NewProc("GetMessageW")
	procTranslateMessage              = user32.NewProc("TranslateMessage")
	procDispatchMessageW              = user32.NewProc("DispatchMessageW")
	procDefWindowProcW                = user32.NewProc("DefWindowProcW")
	procPostQuitMessage               = user32.NewProc("PostQuitMessage")
	procPostMessageW                  = user32.NewProc("PostMessageW")
	procSendMessageW                  = user32.NewProc("SendMessageW")
	procGetWindowTextW                = user32.NewProc("GetWindowTextW")
	procSetWindowTextW                = user32.NewProc("SetWindowTextW")
	procLoadCursorW                   = user32.NewProc("LoadCursorW")
	procLoadIconW                     = user32.NewProc("LoadIconW")
	procDrawIconEx                    = user32.NewProc("DrawIconEx")
	procGetWindowPlacement            = user32.NewProc("GetWindowPlacement")
	procSetWindowPlacement            = user32.NewProc("SetWindowPlacement")
	procGetClientRect                 = user32.NewProc("GetClientRect")
	procScreenToClient                = user32.NewProc("ScreenToClient")
	procIsZoomed                      = user32.NewProc("IsZoomed")
	procMonitorFromRect               = user32.NewProc("MonitorFromRect")
	procMonitorFromWindow             = user32.NewProc("MonitorFromWindow")
	procGetMonitorInfoW               = user32.NewProc("GetMonitorInfoW")
	procBeginPaint                    = user32.NewProc("BeginPaint")
	procEndPaint                      = user32.NewProc("EndPaint")
	procFillRect                      = user32.NewProc("FillRect")
	procDrawTextW                     = user32.NewProc("DrawTextW")
	procInvalidateRect                = user32.NewProc("InvalidateRect")
	procTrackMouseEvent               = user32.NewProc("TrackMouseEvent")
	procSetWindowPos                  = user32.NewProc("SetWindowPos")
	procMoveWindow                    = user32.NewProc("MoveWindow")
	procSetWindowRgn                  = user32.NewProc("SetWindowRgn")
	procGetKeyState                   = user32.NewProc("GetKeyState")
	procCreatePopupMenu               = user32.NewProc("CreatePopupMenu")
	procAppendMenuW                   = user32.NewProc("AppendMenuW")
	procTrackPopupMenu                = user32.NewProc("TrackPopupMenu")
	procDestroyMenu                   = user32.NewProc("DestroyMenu")
	procGetCursorPos                  = user32.NewProc("GetCursorPos")
	procSetForegroundWindow           = user32.NewProc("SetForegroundWindow")
	procSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	procKeybdEvent                    = user32.NewProc("keybd_event")
	procFindWindowW                   = user32.NewProc("FindWindowW")
	procCreateMutexW                  = kernel32.NewProc("CreateMutexW")
	procGetLastError                  = kernel32.NewProc("GetLastError")
	procShellNotifyIconW              = shell32.NewProc("Shell_NotifyIconW")
	procShellExecuteW                 = shell32.NewProc("ShellExecuteW")
	procSHBrowseForFolderW            = shell32.NewProc("SHBrowseForFolderW")
	procSHGetPathFromIDListW          = shell32.NewProc("SHGetPathFromIDListW")
	procCoTaskMemFree                 = ole32.NewProc("CoTaskMemFree")

	procCreateSolidBrush       = gdi32.NewProc("CreateSolidBrush")
	procCreatePen              = gdi32.NewProc("CreatePen")
	procCreateFontW            = gdi32.NewProc("CreateFontW")
	procCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	procBitBlt                 = gdi32.NewProc("BitBlt")
	procDeleteDC               = gdi32.NewProc("DeleteDC")
	procSelectObject           = gdi32.NewProc("SelectObject")
	procDeleteObject           = gdi32.NewProc("DeleteObject")
	procSetBkMode              = gdi32.NewProc("SetBkMode")
	procSetBkColor             = gdi32.NewProc("SetBkColor")
	procSetTextColor           = gdi32.NewProc("SetTextColor")
	procMoveToEx               = gdi32.NewProc("MoveToEx")
	procLineTo                 = gdi32.NewProc("LineTo")
	procRectangle              = gdi32.NewProc("Rectangle")
	procRoundRect              = gdi32.NewProc("RoundRect")
	procEllipse                = gdi32.NewProc("Ellipse")
	procCreateRoundRectRgn     = gdi32.NewProc("CreateRoundRectRgn")
	procGetStockObject         = gdi32.NewProc("GetStockObject")

	procDwmSetWindowAttribute = dwmapi.NewProc("DwmSetWindowAttribute")
)

type point struct{ x, y int32 }
type rect struct{ left, top, right, bottom int32 }

type minMaxInfo struct {
	ptReserved     point
	ptMaxSize      point
	ptMaxPosition  point
	ptMinTrackSize point
	ptMaxTrackSize point
}

type windowPlacement struct {
	length           uint32
	flags            uint32
	showCmd          uint32
	ptMinPosition    point
	ptMaxPosition    point
	rcNormalPosition rect
}

type monitorInfo struct {
	cbSize    uint32
	rcMonitor rect
	rcWork    rect
	dwFlags   uint32
}

type ncCalcSizeParams struct {
	rgrc  [3]rect
	lppos uintptr
}

type paintStruct struct {
	hdc         uintptr
	fErase      int32
	rcPaint     rect
	fRestore    int32
	fIncUpdate  int32
	rgbReserved [32]byte
}

type trackMouseEventStruct struct {
	cbSize      uint32
	dwFlags     uint32
	hwndTrack   uintptr
	dwHoverTime uint32
}

type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
}

type wndClassExW struct {
	size       uint32
	style      uint32
	wndProc    uintptr
	clsExtra   int32
	wndExtra   int32
	instance   uintptr
	icon       uintptr
	cursor     uintptr
	background uintptr
	menuName   *uint16
	className  *uint16
	iconSm     uintptr
}

type charFormat2W struct {
	cbSize          uint32
	dwMask          uint32
	dwEffects       uint32
	yHeight         int32
	yOffset         int32
	crTextColor     uint32
	bCharSet        byte
	bPitchAndFamily byte
	szFaceName      [32]uint16
	wWeight         uint16
	sSpacing        int16
	crBackColor     uint32
	lcid            uint32
	dwCookie        uint32
	sStyle          int16
	wKerning        uint16
	bUnderlineType  byte
	bAnimation      byte
	bRevAuthor      byte
	bUnderlineColor byte
}

func lowWord(l uintptr) int32  { return int32(int16(l & 0xFFFF)) }
func highWord(l uintptr) int32 { return int32(int16((l >> 16) & 0xFFFF)) }
