package main

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	wmNull            = 0x0000
	wmDestroy         = 0x0002
	wmClose           = 0x0010
	wmQueryEndSession = 0x0011
	wmEndSession      = 0x0016
	wmSetFont         = 0x0030
	wmContextMenu     = 0x007B
	wmNCDestroy       = 0x0082
	wmCommand         = 0x0111
	wmTimer           = 0x0113
	wmLButtonDblClk   = 0x0203
	wmRButtonUp       = 0x0205
	wmApp             = 0x8000

	wmTray    = wmApp + 1
	wmRefresh = wmApp + 2
)

const showSettingsMessage = "MailhubNotifyShowSettings"

const (
	menuStatus = 1 + iota
	menuCopy
	menuSettings
	menuReload
	menuAutostart
	menuExit
)

const (
	mfString    = 0x0000
	mfGrayed    = 0x0001
	mfChecked   = 0x0008
	mfSeparator = 0x0800

	tpmLeftAlign   = 0x0000
	tpmRightButton = 0x0002
	tpmBottomAlign = 0x0020
)

const (
	nimAdd    = 0
	nimModify = 1
	nimDelete = 2

	nifMessage = 0x0001
	nifIcon    = 0x0002
	nifTip     = 0x0004

	trayIconID     = 1
	trayTimerID    = 1
	trayRetryMS    = 2000
	idiApplication = 32512

	cfUnicodeText = 13
	gmemMoveable  = 0x0002

	// Window and control styles used by the settings window.
	wsChild         = 0x40000000
	wsVisible       = 0x10000000
	wsTabStop       = 0x00010000
	wsBorder        = 0x00800000
	wsPopup         = 0x80000000
	wsCaption       = 0x00C00000
	wsSysMenu       = 0x00080000
	wsExAppWindow   = 0x00040000
	esAutoHScroll   = 0x0080
	esPassword      = 0x0020
	bsPushButton    = 0x00000000
	bsDefPushButton = 0x00000001
	ssNoPrefix      = 0x0080

	swShow = 5

	smCxScreen = 0
	smCyScreen = 1

	colorBtnFace = 15
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	shell32  = windows.NewLazySystemDLL("shell32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procRegisterClassExW       = user32.NewProc("RegisterClassExW")
	procCreateWindowExW        = user32.NewProc("CreateWindowExW")
	procDefWindowProcW         = user32.NewProc("DefWindowProcW")
	procGetMessageW            = user32.NewProc("GetMessageW")
	procTranslateMessage       = user32.NewProc("TranslateMessage")
	procDispatchMessageW       = user32.NewProc("DispatchMessageW")
	procPostQuitMessage        = user32.NewProc("PostQuitMessage")
	procDestroyWindow          = user32.NewProc("DestroyWindow")
	procPostMessageW           = user32.NewProc("PostMessageW")
	procSetForegroundWindow    = user32.NewProc("SetForegroundWindow")
	procGetCursorPos           = user32.NewProc("GetCursorPos")
	procCreatePopupMenu        = user32.NewProc("CreatePopupMenu")
	procAppendMenuW            = user32.NewProc("AppendMenuW")
	procTrackPopupMenu         = user32.NewProc("TrackPopupMenu")
	procDestroyMenu            = user32.NewProc("DestroyMenu")
	procSetTimer               = user32.NewProc("SetTimer")
	procKillTimer              = user32.NewProc("KillTimer")
	procRegisterWindowMessageW = user32.NewProc("RegisterWindowMessageW")
	procFindWindowW            = user32.NewProc("FindWindowW")
	procLoadIconW              = user32.NewProc("LoadIconW")
	procDestroyIcon            = user32.NewProc("DestroyIcon")
	procSendMessageW           = user32.NewProc("SendMessageW")
	procGetWindowTextW         = user32.NewProc("GetWindowTextW")
	procGetWindowTextLengthW   = user32.NewProc("GetWindowTextLengthW")
	procSetWindowTextW         = user32.NewProc("SetWindowTextW")
	procSetFocus               = user32.NewProc("SetFocus")
	procShowWindow             = user32.NewProc("ShowWindow")
	procIsDialogMessageW       = user32.NewProc("IsDialogMessageW")
	procGetDpiForSystem        = user32.NewProc("GetDpiForSystem")
	procGetSystemMetrics       = user32.NewProc("GetSystemMetrics")
	procAdjustWindowRectEx     = user32.NewProc("AdjustWindowRectEx")
	procGetSysColorBrush       = user32.NewProc("GetSysColorBrush")
	procExtractIconExW         = shell32.NewProc("ExtractIconExW")
	procShellNotifyIconW       = shell32.NewProc("Shell_NotifyIconW")
	procGetModuleHandleW       = kernel32.NewProc("GetModuleHandleW")
	procOpenClipboard          = user32.NewProc("OpenClipboard")
	procEmptyClipboard         = user32.NewProc("EmptyClipboard")
	procSetClipboardData       = user32.NewProc("SetClipboardData")
	procCloseClipboard         = user32.NewProc("CloseClipboard")
	procGlobalAlloc            = kernel32.NewProc("GlobalAlloc")
	procGlobalLock             = kernel32.NewProc("GlobalLock")
	procGlobalUnlock           = kernel32.NewProc("GlobalUnlock")
	procGlobalFree             = kernel32.NewProc("GlobalFree")
	procRtlMoveMemory          = kernel32.NewProc("RtlMoveMemory")

	gdi32            = windows.NewLazySystemDLL("gdi32.dll")
	procCreateFontW  = gdi32.NewProc("CreateFontW")
	procDeleteObject = gdi32.NewProc("DeleteObject")
)

type wndClassEx struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     windows.Handle
	hIcon         windows.Handle
	hCursor       windows.Handle
	hbrBackground windows.Handle
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       windows.Handle
}

type winPoint struct {
	x int32
	y int32
}

type winRect struct {
	left   int32
	top    int32
	right  int32
	bottom int32
}

type winMessage struct {
	hwnd    windows.HWND
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      winPoint
	private uint32
}

// notifyIconData mirrors NOTIFYICONDATAW. The field order and types must match
// the Windows ABI; the 386 build uses 4-byte handles.
type notifyIconData struct {
	cbSize           uint32
	hWnd             windows.HWND
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            windows.Handle
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uVersion         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         windows.GUID
	hBalloonIcon     windows.Handle
}

func apiErrno(err error) error {
	if errno, ok := err.(syscall.Errno); ok && errno == 0 {
		return nil
	}
	return err
}

func getModuleHandle() windows.Handle {
	r, _, _ := procGetModuleHandleW.Call(0)
	return windows.Handle(r)
}

func registerClassEx(wc *wndClassEx) (uint16, error) {
	r, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(wc)))
	if r == 0 {
		return 0, apiErrno(err)
	}
	return uint16(r), nil
}

func createWindowEx(exStyle uint32, className, title string, style uint32, x, y, w, h int32, parent windows.HWND, menu windows.Handle, instance windows.Handle) (windows.HWND, error) {
	classPtr, err := windows.UTF16PtrFromString(className)
	if err != nil {
		return 0, err
	}
	titlePtr, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return 0, err
	}
	r, _, callErr := procCreateWindowExW.Call(
		uintptr(exStyle),
		uintptr(unsafe.Pointer(classPtr)),
		uintptr(unsafe.Pointer(titlePtr)),
		uintptr(style),
		uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		uintptr(parent),
		uintptr(menu),
		uintptr(instance),
		0,
	)
	if r == 0 {
		return 0, apiErrno(callErr)
	}
	return windows.HWND(r), nil
}

func defWindowProc(hwnd windows.HWND, msg uint32, wParam, lParam uintptr) uintptr {
	r, _, _ := procDefWindowProcW.Call(uintptr(hwnd), uintptr(msg), wParam, lParam)
	return r
}

func getMessage(msg *winMessage) int32 {
	r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(msg)), 0, 0, 0)
	return int32(r)
}

func translateMessage(msg *winMessage) {
	_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(msg)))
}

func dispatchMessage(msg *winMessage) {
	_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(msg)))
}

func postQuitMessage(code int32) {
	_, _, _ = procPostQuitMessage.Call(uintptr(code))
}

func destroyWindow(hwnd windows.HWND) {
	_, _, _ = procDestroyWindow.Call(uintptr(hwnd))
}

func postMessage(hwnd windows.HWND, msg uint32, wParam, lParam uintptr) {
	if hwnd == 0 {
		return
	}
	_, _, _ = procPostMessageW.Call(uintptr(hwnd), uintptr(msg), wParam, lParam)
}

func registerWindowMessage(name string) uint32 {
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0
	}
	r, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(p)))
	return uint32(r)
}

func setTimer(hwnd windows.HWND, id uintptr, ms uint32) {
	_, _, _ = procSetTimer.Call(uintptr(hwnd), id, uintptr(ms), 0)
}

func killTimer(hwnd windows.HWND, id uintptr) {
	_, _, _ = procKillTimer.Call(uintptr(hwnd), id)
}

func copyUTF16(dst []uint16, s string) {
	if len(dst) == 0 {
		return
	}
	for i := range dst {
		dst[i] = 0
	}
	u, err := windows.UTF16FromString(s)
	if err != nil {
		return
	}
	if len(u) > len(dst) {
		u = u[:len(dst)-1]
		u = append(u, 0)
	}
	copy(dst, u)
}

func loadStockIcon() windows.Handle {
	r, _, _ := procLoadIconW.Call(0, uintptr(idiApplication))
	return windows.Handle(r)
}

func destroyIcon(icon windows.Handle) {
	if icon != 0 {
		_, _, _ = procDestroyIcon.Call(uintptr(icon))
	}
}

func extractIcons(path string) (large, small windows.Handle, ok bool) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, 0, false
	}
	var l, s uintptr
	r, _, _ := procExtractIconExW.Call(
		uintptr(unsafe.Pointer(p)),
		0,
		uintptr(unsafe.Pointer(&l)),
		uintptr(unsafe.Pointer(&s)),
		1,
	)
	if r == 0 || (l == 0 && s == 0) {
		return 0, 0, false
	}
	return windows.Handle(l), windows.Handle(s), true
}

func findWindow(className, title string) windows.HWND {
	classPtr, err := windows.UTF16PtrFromString(className)
	if err != nil {
		return 0
	}
	var titlePtr *uint16
	if title != "" {
		if titlePtr, err = windows.UTF16PtrFromString(title); err != nil {
			return 0
		}
	}
	r, _, _ := procFindWindowW.Call(
		uintptr(unsafe.Pointer(classPtr)),
		uintptr(unsafe.Pointer(titlePtr)),
	)
	return windows.HWND(r)
}

func sendMessage(hwnd windows.HWND, msg uint32, wParam, lParam uintptr) uintptr {
	r, _, _ := procSendMessageW.Call(uintptr(hwnd), uintptr(msg), wParam, lParam)
	return r
}

func windowText(hwnd windows.HWND) string {
	if hwnd == 0 {
		return ""
	}
	n, _, _ := procGetWindowTextLengthW.Call(uintptr(hwnd))
	if n == 0 {
		return ""
	}
	buf := make([]uint16, n+1)
	_, _, _ = procGetWindowTextW.Call(
		uintptr(hwnd),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
	)
	return windows.UTF16ToString(buf)
}

func setWindowText(hwnd windows.HWND, text string) {
	if hwnd == 0 {
		return
	}
	p, err := windows.UTF16PtrFromString(text)
	if err != nil {
		return
	}
	_, _, _ = procSetWindowTextW.Call(uintptr(hwnd), uintptr(unsafe.Pointer(p)))
}

func setFocus(hwnd windows.HWND) {
	if hwnd != 0 {
		_, _, _ = procSetFocus.Call(uintptr(hwnd))
	}
}

func showWindow(hwnd windows.HWND, cmd int32) {
	if hwnd != 0 {
		_, _, _ = procShowWindow.Call(uintptr(hwnd), uintptr(cmd))
	}
}

func isDialogMessage(hwnd windows.HWND, msg *winMessage) bool {
	r, _, _ := procIsDialogMessageW.Call(uintptr(hwnd), uintptr(unsafe.Pointer(msg)))
	return r != 0
}

func systemDPI() int {
	if procGetDpiForSystem.Find() == nil {
		if r, _, _ := procGetDpiForSystem.Call(); r > 0 && r < 1000 {
			return int(r)
		}
	}
	return 96
}

func getSystemMetrics(index int32) int32 {
	r, _, _ := procGetSystemMetrics.Call(uintptr(index))
	return int32(r)
}

func adjustWindowRectEx(rect *winRect, style uint32, menu bool, exStyle uint32) {
	var menuValue uintptr
	if menu {
		menuValue = 1
	}
	_, _, _ = procAdjustWindowRectEx.Call(
		uintptr(unsafe.Pointer(rect)),
		uintptr(style),
		menuValue,
		uintptr(exStyle),
	)
}

func sysColorBrush(index uintptr) windows.Handle {
	r, _, _ := procGetSysColorBrush.Call(index)
	return windows.Handle(r)
}

func createUIFont(dpi int) windows.Handle {
	height := int32(-(9*dpi + 36) / 72)
	face, err := windows.UTF16PtrFromString("Microsoft YaHei UI")
	if err != nil {
		return 0
	}
	r, _, _ := procCreateFontW.Call(
		uintptr(height),
		0, 0, 0,
		400, // FW_NORMAL
		0, 0, 0,
		1, // DEFAULT_CHARSET
		0, 0, 0, 0,
		uintptr(unsafe.Pointer(face)),
	)
	return windows.Handle(r)
}

func deleteObject(h windows.Handle) {
	if h != 0 {
		_, _, _ = procDeleteObject.Call(uintptr(h))
	}
}
