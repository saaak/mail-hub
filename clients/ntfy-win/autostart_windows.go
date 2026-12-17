package main

import (
	"errors"
	"fmt"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const (
	runKeyPath   = `Software\Microsoft\Windows\CurrentVersion\Run`
	runValueName = "MailhubNtfy"
)

func registerProtocol(exePath string) error {
	base := `Software\Classes\` + protocolScheme
	key, _, err := registry.CreateKey(registry.CURRENT_USER, base, registry.WRITE)
	if err != nil {
		return err
	}
	defer key.Close()
	if err := key.SetStringValue("", "mail-hub ntfy 验证码客户端"); err != nil {
		return err
	}
	if err := key.SetStringValue("URL Protocol", ""); err != nil {
		return err
	}

	commandKey, _, err := registry.CreateKey(registry.CURRENT_USER, base+`\shell\open\command`, registry.WRITE)
	if err != nil {
		return err
	}
	defer commandKey.Close()
	command := fmt.Sprintf(`"%s" "%%1"`, exePath)
	return commandKey.SetStringValue("", command)
}

func autostartValue(exePath string) string {
	return fmt.Sprintf(`"%s" --autostart`, exePath)
}

func autostartEnabled() bool {
	key, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer key.Close()
	_, _, err = key.GetStringValue(runValueName)
	return err == nil
}

func setAutostart(exePath string, enabled bool) error {
	if enabled {
		key, _, err := registry.CreateKey(registry.CURRENT_USER, runKeyPath, registry.WRITE)
		if err != nil {
			return err
		}
		defer key.Close()
		return key.SetStringValue(runValueName, autostartValue(exePath))
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.SET_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return err
	}
	defer key.Close()
	if err := key.DeleteValue(runValueName); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}

func (a *application) autostartEnabled() bool {
	return autostartEnabled()
}

func (a *application) toggleAutostart() {
	on := !autostartEnabled()
	if err := setAutostart(a.exePath, on); err != nil {
		a.logf("设置开机启动失败：%v", err)
		a.enqueueToast(toastRequest{Title: "开机启动设置失败", Body: strings.TrimSpace(err.Error())})
		return
	}
	a.logf("开机启动已%s", map[bool]string{true: "开启", false: "关闭"}[on])
}
