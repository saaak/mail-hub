package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"mailhub/win-notify/internal/core"
)

type toastRequest = core.ToastRequest

func (a *application) toastLoop() {
	for {
		select {
		case <-a.ctx.Done():
			return
		case req := <-a.toastCh:
			if a.ctx.Err() != nil {
				return
			}
			a.logf("准备显示通知")
			ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
			action := ""
			if req.Code != "" {
				action = protocolURI(req.Code, a.sessionKey)
			}
			err := showToast(ctx, req, a.iconURI, action)
			cancel()
			if err != nil {
				a.logf("显示 Windows 通知失败：%v", err)
			} else {
				a.logf("已提交 Windows 通知")
			}
		}
	}
}

func showToast(ctx context.Context, req toastRequest, iconURI, actionURI string) error {
	xmlText := core.BuildToastXML(req, iconURI, actionURI)
	script := core.BuildToastScript(xmlText, req.Code != "")
	encoded := core.PowerShellEncodedCommand(script)

	cmd := exec.CommandContext(ctx, powershellPath(),
		"-NoProfile",
		"-NonInteractive",
		"-ExecutionPolicy", "Bypass",
		"-WindowStyle", "Hidden",
		"-EncodedCommand", encoded,
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(stderr.String())
		if detail != "" {
			if actionURI != "" {
				detail = strings.ReplaceAll(detail, actionURI, protocolScheme+"://…")
				detail = strings.ReplaceAll(detail, core.XMLEscape(actionURI), protocolScheme+"://…")
			}
			if req.Code != "" {
				detail = strings.ReplaceAll(detail, req.Code, "***")
			}
			return fmt.Errorf("%w：%s", err, truncateRunes(singleLine(detail), 300))
		}
		return err
	}
	return nil
}

func powershellPath() string {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	// A 32-bit process on 64-bit Windows sees Sysnative as the real System32.
	// Prefer native PowerShell when it exists; otherwise use the regular path.
	candidates := []string{
		filepath.Join(root, "Sysnative", "WindowsPowerShell", "v1.0", "powershell.exe"),
		filepath.Join(root, "System32", "WindowsPowerShell", "v1.0", "powershell.exe"),
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return "powershell.exe"
}
