package main

import (
	"errors"
	"fmt"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"mailhub/win-notify/internal/core"
)

const (
	windowClassName    = "MailhubNotifyTrayWindow"
	wsOverlappedWindow = 0x00CF0000
)

var (
	theApp          *application
	wndProcCallback = syscall.NewCallback(wndProc)
)

func wndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	a := theApp
	if a == nil {
		return defWindowProc(windows.HWND(hwnd), uint32(msg), wParam, lParam)
	}
	switch uint32(msg) {
	case wmTray:
		switch lParam {
		case wmRButtonUp, wmContextMenu:
			a.showTrayMenu()
		case wmLButtonDblClk:
			a.trayDoubleClick()
		}
		return 0
	case wmRefresh:
		a.refreshTray()
		return 0
	case wmCommand:
		a.onMenuCommand(uint16(wParam))
		return 0
	case wmTimer:
		if wParam == trayTimerID {
			a.addTray()
		}
		return 0
	case wmClose:
		destroyWindow(windows.HWND(hwnd))
		return 0
	case wmDestroy:
		a.removeTray()
		postQuitMessage(0)
		return 0
	case wmQueryEndSession:
		return 1
	case wmEndSession:
		if wParam != 0 {
			a.closeSettings()
			a.cancel()
			a.stopWorker()
			destroyWindow(windows.HWND(hwnd))
		}
		return 0
	}
	if a.wmTaskbarCreated != 0 && uint32(msg) == a.wmTaskbarCreated {
		// Explorer restarted; the old icon is gone.
		a.trayAdded = false
		a.addTray()
		return 0
	}
	if a.wmShowSettings != 0 && uint32(msg) == a.wmShowSettings {
		// A second launch of the exe asks the running instance to show settings.
		a.openSettings()
		return 0
	}
	return defWindowProc(windows.HWND(hwnd), uint32(msg), wParam, lParam)
}

func (a *application) initWindow() error {
	if a.trayIcon == 0 {
		a.trayIcon = loadStockIcon()
	}
	wc := wndClassEx{
		cbSize:        uint32(unsafe.Sizeof(wndClassEx{})),
		lpfnWndProc:   wndProcCallback,
		hInstance:     a.instance,
		hIcon:         a.iconLarge,
		hIconSm:       a.trayIcon,
		lpszClassName: mustUTF16(windowClassName),
	}
	if _, err := registerClassEx(&wc); err != nil && !errors.Is(err, windows.ERROR_CLASS_ALREADY_EXISTS) {
		return fmt.Errorf("注册窗口类失败：%w", err)
	}
	theApp = a
	hwnd, err := createWindowEx(
		0,
		windowClassName,
		"mail-hub 通知",
		wsOverlappedWindow,
		0, 0, 0, 0,
		0, 0, a.instance,
	)
	if err != nil {
		theApp = nil
		return fmt.Errorf("创建托盘窗口失败：%w", err)
	}
	a.hwnd = hwnd
	a.wmTaskbarCreated = registerWindowMessage("TaskbarCreated")
	a.wmShowSettings = registerWindowMessage(showSettingsMessage)
	a.addTray()
	return nil
}

func mustUTF16(s string) *uint16 {
	p, _ := windows.UTF16PtrFromString(s)
	return p
}

func (a *application) runMessageLoop() {
	var msg winMessage
	for {
		ret := getMessage(&msg)
		if ret == 0 || ret == -1 {
			return
		}
		if a.settingsHwnd != 0 && isDialogMessage(a.settingsHwnd, &msg) {
			continue
		}
		translateMessage(&msg)
		dispatchMessage(&msg)
	}
}

func (a *application) notifyIcon(flags uint32) notifyIconData {
	nid := notifyIconData{
		cbSize:           uint32(unsafe.Sizeof(notifyIconData{})),
		hWnd:             a.hwnd,
		uID:              trayIconID,
		uFlags:           flags,
		uCallbackMessage: wmTray,
		hIcon:            a.trayIcon,
	}
	if flags&nifTip != 0 {
		copyUTF16(nid.szTip[:], a.trayTooltip())
	}
	return nid
}

func (a *application) addTray() {
	if a.hwnd == 0 {
		return
	}
	nid := a.notifyIcon(nifMessage | nifIcon | nifTip)
	r, _, err := procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
	if r == 0 {
		a.trayAdded = false
		a.logf("添加托盘图标失败：%v", apiErrno(err))
		setTimer(a.hwnd, trayTimerID, trayRetryMS)
		return
	}
	a.trayAdded = true
	killTimer(a.hwnd, trayTimerID)
}

func (a *application) refreshTray() {
	if a.hwnd == 0 {
		return
	}
	if !a.trayAdded {
		a.addTray()
		return
	}
	nid := a.notifyIcon(nifTip)
	r, _, _ := procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
	if r == 0 {
		// The icon may have been removed by an Explorer restart before
		// TaskbarCreated arrived. Put it back.
		a.trayAdded = false
		a.addTray()
	}
}

func (a *application) removeTray() {
	if a.hwnd != 0 {
		killTimer(a.hwnd, trayTimerID)
	}
	if a.trayAdded && a.hwnd != 0 {
		nid := a.notifyIcon(0)
		_, _, _ = procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
	}
	a.trayAdded = false
}

func (a *application) trayTooltip() string {
	snap := a.snapshot()
	tip := "mail-hub 通知"
	if snap.status != "" {
		tip += " · " + snap.status
	}
	if snap.lastCode != "" {
		tip += " · 最近验证码 " + snap.lastCode
	}
	return truncateRunes(singleLine(tip), 110)
}

func (a *application) showTrayMenu() {
	snap := a.snapshot()
	hmenu, _, _ := procCreatePopupMenu.Call()
	if hmenu == 0 {
		return
	}
	defer procDestroyMenu.Call(hmenu)

	status := "状态：" + snap.status
	if snap.detail != "" {
		status += "（" + singleLine(snap.detail) + "）"
	}
	appendMenuItem(hmenu, menuStatus, mfString|mfGrayed, truncateRunes(status, 90))
	copyFlags := uint32(mfString)
	copyLabel := "复制最近验证码"
	if snap.lastCode == "" {
		copyFlags |= mfGrayed
	} else {
		copyLabel += "（" + snap.lastCode + "）"
	}
	appendMenuItem(hmenu, menuCopy, copyFlags, copyLabel)
	appendMenuItem(hmenu, 0, mfSeparator, "")
	appendMenuItem(hmenu, menuSettings, mfString, "设置…")
	appendMenuItem(hmenu, menuReload, mfString, "重新加载配置")
	autostartFlags := uint32(mfString)
	if a.autostartEnabled() {
		autostartFlags |= mfChecked
	}
	appendMenuItem(hmenu, menuAutostart, autostartFlags, "开机启动")
	appendMenuItem(hmenu, 0, mfSeparator, "")
	appendMenuItem(hmenu, menuExit, mfString, "退出")

	var pt winPoint
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	_, _, _ = procSetForegroundWindow.Call(uintptr(a.hwnd))
	_, _, _ = procTrackPopupMenu.Call(
		hmenu,
		tpmLeftAlign|tpmRightButton|tpmBottomAlign,
		uintptr(pt.x), uintptr(pt.y),
		0,
		uintptr(a.hwnd),
		0,
	)
	postMessage(a.hwnd, wmNull, 0, 0)
}

func appendMenuItem(menu uintptr, id uint16, flags uint32, label string) {
	var labelPtr *uint16
	if label != "" {
		labelPtr = mustUTF16(menuEscape(label))
	}
	_, _, _ = procAppendMenuW.Call(menu, uintptr(flags), uintptr(id), uintptr(unsafe.Pointer(labelPtr)))
}

func menuEscape(s string) string {
	return strings.ReplaceAll(s, "&", "&&")
}

func (a *application) onMenuCommand(id uint16) {
	switch id {
	case menuCopy:
		snap := a.snapshot()
		if snap.lastCode != "" {
			a.copyCode(snap.lastCode)
		}
	case menuSettings:
		a.openSettings()
	case menuReload:
		a.reloadConfig(true)
	case menuAutostart:
		a.toggleAutostart()
	case menuExit:
		a.closeSettings()
		a.cancel()
		a.stopWorker()
		destroyWindow(a.hwnd)
	}
}

func (a *application) trayDoubleClick() {
	snap := a.snapshot()
	if snap.lastCode != "" {
		a.copyCode(snap.lastCode)
		return
	}
	a.openSettings()
}

func singleLine(s string) string {
	return core.SingleLine(s)
}

func truncateRunes(s string, max int) string {
	return core.TruncateRunes(s, max)
}
