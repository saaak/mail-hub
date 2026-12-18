package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"mailhub/win-notify/internal/core"
)

const (
	settingsClassName = "MailhubNotifySettingsWindow"

	idSettingsSave   = 3001
	idSettingsClose  = 3002
	idSettingsCopy   = 3003
	idTokenCopy      = 3004
	idTokenRegen     = 3005
	idAddress        = 3101
	idToken          = 3102
	idPort           = 3103
	idSettingsStatus = 3104

	idCancel = 2

	esMultiline   = 0x0004
	esAutoVScroll = 0x0040
	esReadOnly    = 0x0800
	wsVScroll     = 0x00200000
)

var settingsWndProcCallback = syscall.NewCallback(settingsWndProc)

func settingsWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	a := theApp
	if a == nil {
		return defWindowProc(windows.HWND(hwnd), uint32(msg), wParam, lParam)
	}
	switch uint32(msg) {
	case wmCommand:
		switch uint16(wParam & 0xffff) {
		case idSettingsSave:
			a.saveSettings(windows.HWND(hwnd))
		case idSettingsCopy:
			a.copySettingsURL()
		case idTokenCopy:
			a.copySettingsToken()
		case idTokenRegen:
			a.regenerateToken()
		case idSettingsClose, idCancel:
			destroyWindow(windows.HWND(hwnd))
		}
		return 0
	case wmClose:
		destroyWindow(windows.HWND(hwnd))
		return 0
	case wmNCDestroy:
		a.settingsClosed(windows.HWND(hwnd))
	}
	return defWindowProc(windows.HWND(hwnd), uint32(msg), wParam, lParam)
}

func (a *application) ensureSettingsClass() error {
	wc := wndClassEx{
		cbSize:        uint32(unsafe.Sizeof(wndClassEx{})),
		style:         0x0003, // CS_HREDRAW | CS_VREDRAW
		lpfnWndProc:   settingsWndProcCallback,
		hInstance:     a.instance,
		hIcon:         a.iconLarge,
		hIconSm:       a.iconSmall,
		hbrBackground: sysColorBrush(colorBtnFace),
		lpszClassName: mustUTF16(settingsClassName),
	}
	if _, err := registerClassEx(&wc); err != nil && !errors.Is(err, windows.ERROR_CLASS_ALREADY_EXISTS) {
		return fmt.Errorf("注册设置窗口类失败：%w", err)
	}
	return nil
}

// openSettings shows the connection-info window: the address and token that
// the user enters into mail-hub as a "Windows 桌面" channel.
func (a *application) openSettings() {
	if a.settingsHwnd != 0 {
		showWindow(a.settingsHwnd, swShow)
		_, _, _ = procSetForegroundWindow.Call(uintptr(a.settingsHwnd))
		setFocus(a.addressEdit)
		return
	}
	if err := a.ensureSettingsClass(); err != nil {
		a.showError("mail-hub 通知 设置", err.Error())
		return
	}

	dpi := systemDPI()
	scale := func(v int) int32 {
		return int32((v*dpi + 48) / 96)
	}
	clientW, clientH := scale(500), scale(440)
	style := uint32(wsPopup | wsCaption | wsSysMenu)
	exStyle := uint32(wsExAppWindow)
	rect := winRect{right: clientW, bottom: clientH}
	adjustWindowRectEx(&rect, style, false, exStyle)
	outerW, outerH := rect.right-rect.left, rect.bottom-rect.top
	x := (getSystemMetrics(smCxScreen) - outerW) / 2
	y := (getSystemMetrics(smCyScreen) - outerH) / 2
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}

	hwnd, err := createWindowEx(exStyle, settingsClassName, "mail-hub 通知 · 连接信息", style, x, y, outerW, outerH, 0, 0, a.instance)
	if err != nil {
		a.showError("mail-hub 通知 设置", "无法创建设置窗口："+err.Error())
		return
	}
	a.settingsHwnd = hwnd
	a.settingsFont = createUIFont(dpi)

	font := a.settingsFont
	margin := scale(18)
	labelH := scale(18)
	editH := scale(26)
	fieldW := clientW - 2*margin
	yPos := scale(16)

	addLabel := func(text string) error {
		_, err := createChild(hwnd, "STATIC", text, wsChild|wsVisible|ssNoPrefix, 0, margin, yPos, fieldW, labelH, font)
		yPos += labelH + scale(4)
		return err
	}
	addEdit := func(text string, style uint32, id uint16, height int32) (windows.HWND, error) {
		edit, err := createChild(hwnd, "EDIT", text, style, id, margin, yPos, fieldW, height, font)
		yPos += height + scale(8)
		return edit, err
	}
	addButton := func(text string, id uint16, xShift int32, width, height int32) error {
		_, err := createChild(hwnd, "BUTTON", text, wsChild|wsVisible|wsTabStop|bsPushButton, id, margin+xShift, yPos, width, height, font)
		return err
	}

	if err := addLabel("本机推送地址（在 mail-hub「渠道」页填这个）"); err != nil {
		a.settingsCreateFailed(hwnd, err)
		return
	}
	if a.addressEdit, err = addEdit("", wsChild|wsVisible|wsTabStop|wsBorder|esMultiline|esReadOnly|esAutoVScroll|wsVScroll, idAddress, scale(46)); err != nil {
		a.settingsCreateFailed(hwnd, err)
		return
	}
	if err := addButton("复制地址", idSettingsCopy, 0, scale(100), editH); err != nil {
		a.settingsCreateFailed(hwnd, err)
		return
	}
	yPos += editH + scale(14)

	if err := addLabel("访问令牌（在 mail-hub 渠道里填同样这个值）"); err != nil {
		a.settingsCreateFailed(hwnd, err)
		return
	}
	if a.tokenEdit, err = addEdit("", wsChild|wsVisible|wsTabStop|wsBorder|esAutoHScroll, idToken, editH); err != nil {
		a.settingsCreateFailed(hwnd, err)
		return
	}
	if err := addButton("重新生成令牌", idTokenRegen, 0, scale(120), editH); err != nil {
		a.settingsCreateFailed(hwnd, err)
		return
	}
	if err := addButton("复制令牌", idTokenCopy, scale(128), scale(100), editH); err != nil {
		a.settingsCreateFailed(hwnd, err)
		return
	}
	yPos += editH + scale(14)

	if err := addLabel("监听端口"); err != nil {
		a.settingsCreateFailed(hwnd, err)
		return
	}
	if a.portEdit, err = addEdit("", wsChild|wsVisible|wsTabStop|wsBorder|esAutoHScroll, idPort, editH); err != nil {
		a.settingsCreateFailed(hwnd, err)
		return
	}
	yPos += scale(4)

	hint := "把上面的地址和令牌填到 mail-hub 的「渠道」页，类型选「Windows 桌面（局域网直推）」，点测试后这里会弹出通知。\n客户端与 mail-hub 需在同一局域网；Windows 防火墙第一次可能询问，请允许「专用网络」。\n这个端口只建议在局域网使用，不要映射到公网；修改令牌后要在 mail-hub 渠道里同步更新。"
	if _, err := createChild(hwnd, "STATIC", hint, wsChild|wsVisible|ssNoPrefix, 0, margin, yPos, fieldW, scale(62), font); err != nil {
		a.settingsCreateFailed(hwnd, err)
		return
	}
	yPos += scale(66)

	if a.statusText, err = createChild(hwnd, "STATIC", "", wsChild|wsVisible|ssNoPrefix, idSettingsStatus, margin, yPos, fieldW, scale(18), font); err != nil {
		a.settingsCreateFailed(hwnd, err)
		return
	}

	btnW, btnH := scale(110), scale(28)
	btnY := clientH - scale(16) - btnH
	saveX := clientW - margin - 2*btnW - scale(8)
	if _, err := createChild(hwnd, "BUTTON", "保存并应用", wsChild|wsVisible|wsTabStop|bsDefPushButton, idSettingsSave, saveX, btnY, btnW, btnH, font); err != nil {
		a.settingsCreateFailed(hwnd, err)
		return
	}
	if _, err := createChild(hwnd, "BUTTON", "关闭", wsChild|wsVisible|wsTabStop|bsPushButton, idSettingsClose, clientW-margin-btnW, btnY, btnW, btnH, font); err != nil {
		a.settingsCreateFailed(hwnd, err)
		return
	}

	a.fillSettingsFields(a.settingsConfig())
	a.setSettingsStatus("首次使用：先在 mail-hub 添加这个渠道并点「测试」。")

	showWindow(hwnd, swShow)
	_, _, _ = procSetForegroundWindow.Call(uintptr(hwnd))
	setFocus(a.addressEdit)
}

func (a *application) settingsCreateFailed(hwnd windows.HWND, err error) {
	destroyWindow(hwnd)
	a.showError("mail-hub 通知 设置", "无法创建设置窗口："+err.Error())
}

func (a *application) settingsConfig() core.Config {
	cfg := a.currentConfig()
	if cfg.Token != "" && cfg.Port != 0 {
		return cfg
	}
	if loaded, err := a.loadConfig(); err == nil {
		return loaded
	}
	return core.DefaultConfig()
}

func (a *application) fillSettingsFields(cfg core.Config) {
	if cfg.Port == 0 {
		cfg.Port = core.DefaultPort
	}
	setWindowText(a.addressEdit, strings.Join(lanURLs(cfg.Port), "\n"))
	setWindowText(a.tokenEdit, cfg.Token)
	setWindowText(a.portEdit, strconv.Itoa(cfg.Port))
}

func (a *application) saveSettings(hwnd windows.HWND) {
	port, err := strconv.Atoi(strings.TrimSpace(windowText(a.portEdit)))
	if err != nil {
		a.showMessage(hwnd, "mail-hub 通知 设置", "端口需为数字（1024–65535）", windows.MB_OK|windows.MB_ICONWARNING)
		return
	}
	cfg := core.Config{
		Port:  port,
		Token: windowText(a.tokenEdit),
	}
	if err := cfg.Normalize(); err != nil {
		a.showMessage(hwnd, "mail-hub 通知 设置", err.Error(), windows.MB_OK|windows.MB_ICONWARNING)
		return
	}
	if err := core.SaveConfig(a.cfgPath, cfg); err != nil {
		a.showMessage(hwnd, "mail-hub 通知 设置", "保存配置失败："+err.Error(), windows.MB_OK|windows.MB_ICONERROR)
		return
	}
	a.logf("设置已保存：端口=%d token=%t", cfg.Port, cfg.Token != "")
	a.fillSettingsFields(cfg)
	a.reloadConfig(false)
	if snap := a.snapshot(); snap.status == "监听失败" {
		a.setSettingsStatus("已保存，但" + snap.detail)
		return
	}
	a.setSettingsStatus(fmt.Sprintf("已保存并应用，正在监听端口 %d", cfg.Port))
}

func (a *application) copySettingsURL() {
	url := firstLine(windowText(a.addressEdit))
	if url == "" {
		a.setSettingsStatus("没有可复制的地址")
		return
	}
	if err := copyToClipboard(url); err != nil {
		a.setSettingsStatus("复制失败：" + err.Error())
		return
	}
	a.setSettingsStatus("已复制推送地址：" + url)
}

func (a *application) copySettingsToken() {
	token := strings.TrimSpace(windowText(a.tokenEdit))
	if token == "" {
		a.setSettingsStatus("没有可复制的令牌")
		return
	}
	if err := copyToClipboard(token); err != nil {
		a.setSettingsStatus("复制失败：" + err.Error())
		return
	}
	a.setSettingsStatus("已复制访问令牌")
}

func (a *application) regenerateToken() {
	token, err := core.GenerateToken()
	if err != nil {
		a.setSettingsStatus("生成令牌失败：" + err.Error())
		return
	}
	setWindowText(a.tokenEdit, token)
	a.setSettingsStatus("已生成新令牌，点「保存并应用」后生效，并需在 mail-hub 渠道里同步更新")
}

func (a *application) setSettingsStatus(text string) {
	if a.statusText != 0 {
		setWindowText(a.statusText, text)
	}
}

func (a *application) settingsClosed(hwnd windows.HWND) {
	if a.settingsHwnd != hwnd {
		return
	}
	a.settingsHwnd = 0
	a.addressEdit, a.tokenEdit, a.portEdit, a.statusText = 0, 0, 0, 0
	if a.settingsFont != 0 {
		deleteObject(a.settingsFont)
		a.settingsFont = 0
	}
}

func (a *application) closeSettings() {
	if a.settingsHwnd != 0 {
		destroyWindow(a.settingsHwnd)
	}
}

func createChild(parent windows.HWND, class, text string, style uint32, id uint16, x, y, w, h int32, font windows.Handle) (windows.HWND, error) {
	hwnd, err := createWindowEx(0, class, text, style, x, y, w, h, parent, windows.Handle(uintptr(id)), getModuleHandle())
	if err != nil {
		return 0, err
	}
	if font != 0 {
		sendMessage(hwnd, wmSetFont, uintptr(font), 1)
	}
	return hwnd, nil
}

func firstLine(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	for _, line := range strings.Split(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}
