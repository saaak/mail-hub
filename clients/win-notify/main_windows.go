package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"golang.org/x/sys/windows"

	"mailhub/win-notify/internal/core"
)

var version = "dev"

type appState struct {
	status   string
	detail   string
	lastCode string
}

type application struct {
	ctx    context.Context
	cancel context.CancelFunc

	exePath    string
	cfgPath    string
	dataDir    string
	logPath    string
	sessionKey string
	iconURI    string

	instance         windows.Handle
	hwnd             windows.HWND
	wmTaskbarCreated uint32
	wmShowSettings   uint32
	iconLarge        windows.Handle
	iconSmall        windows.Handle
	trayIcon         windows.Handle
	iconsOwned       bool
	trayAdded        bool

	// Settings window handles. Only touched from the UI thread.
	settingsHwnd windows.HWND
	settingsFont windows.Handle
	addressEdit  windows.HWND
	tokenEdit    windows.HWND
	portEdit     windows.HWND
	statusText   windows.HWND

	mu           sync.Mutex
	gen          uint64
	workerCancel context.CancelFunc
	listener     net.Listener
	status       string
	detail       string
	lastCode     string
	config       core.Config

	toastCh chan toastRequest
	logMu   sync.Mutex
}

func main() {
	os.Exit(run())
}

func run() int {
	// The hidden window and its message loop must stay on the same OS thread.
	runtime.LockOSThread()

	args := os.Args[1:]
	if tryProtocolActivation(args) {
		return 0
	}
	fromAutostart := false
	for _, arg := range args {
		if arg == "--autostart" {
			fromAutostart = true
		}
	}

	mutexName, _ := windows.UTF16PtrFromString(`Local\MailhubNotify`)
	mutex, err := windows.CreateMutex(nil, false, mutexName)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		if mutex != 0 {
			windows.CloseHandle(mutex)
		}
		// Launched a second time from Explorer: ask the running instance to
		// show its connection info instead of silently doing nothing.
		if !fromAutostart {
			if hwnd := findWindow(windowClassName, ""); hwnd != 0 {
				postMessage(hwnd, registerWindowMessage(showSettingsMessage), 0, 0)
			}
		}
		return 0
	}
	if err != nil {
		showFatal("mail-hub 通知 启动失败", fmt.Sprintf("无法创建单实例锁：%v", err))
		return 1
	}
	defer windows.CloseHandle(mutex)

	a, err := newApplication()
	if err != nil {
		showFatal("mail-hub 通知 启动失败", err.Error())
		return 1
	}
	a.loadIcons()
	if err := a.initWindow(); err != nil {
		showFatal("mail-hub 通知 启动失败", err.Error())
		return 1
	}

	if err := registerProtocol(a.exePath); err != nil {
		a.logf("注册 mailhubnotify 协议失败：%v", err)
	}
	if autostartEnabled() {
		// Keep the startup path current if the portable exe was moved.
		if err := setAutostart(a.exePath, true); err != nil {
			a.logf("刷新开机启动路径失败：%v", err)
		}
	}

	go a.toastLoop()
	a.reloadConfig(!fromAutostart)
	if !fromAutostart {
		// Manual launch shows the address/token that mail-hub needs.
		a.openSettings()
	}
	a.runMessageLoop()

	a.cancel()
	a.stopWorker()
	a.cleanupIcons()
	return 0
}

func newApplication() (*application, error) {
	exePath, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("无法定位程序自身：%w", err)
	}
	if resolved, err := filepath.EvalSymlinks(exePath); err == nil {
		exePath = resolved
	}
	dataDir := appDataDir()
	_ = os.MkdirAll(dataDir, 0o700)

	ctx, cancel := context.WithCancel(context.Background())
	a := &application{
		ctx:      ctx,
		cancel:   cancel,
		exePath:  exePath,
		cfgPath:  filepath.Join(dataDir, "config.json"),
		dataDir:  dataDir,
		logPath:  filepath.Join(dataDir, "client.log"),
		status:   "正在启动…",
		toastCh:  make(chan toastRequest, 32),
		instance: getModuleHandle(),
	}
	if key, err := ensureSessionKey(); err != nil {
		a.logf("协议密钥不可用：%v", err)
	} else {
		a.sessionKey = key
	}
	a.iconURI = prepareToastIcon(dataDir)
	a.logf("启动 mailhub-notify %s（%s）", version, exePath)
	return a, nil
}

func (a *application) loadIcons() {
	if large, small, ok := extractIcons(a.exePath); ok {
		a.iconLarge = large
		a.iconSmall = small
		a.iconsOwned = true
		if small != 0 {
			a.trayIcon = small
		} else {
			a.trayIcon = large
		}
		return
	}
	stock := loadStockIcon()
	a.iconLarge = stock
	a.iconSmall = stock
	a.trayIcon = stock
}

func (a *application) cleanupIcons() {
	if !a.iconsOwned {
		return
	}
	destroyIcon(a.iconLarge)
	if a.iconSmall != 0 && a.iconSmall != a.iconLarge {
		destroyIcon(a.iconSmall)
	}
	a.iconsOwned = false
}

func (a *application) snapshot() appState {
	a.mu.Lock()
	defer a.mu.Unlock()
	return appState{status: a.status, detail: a.detail, lastCode: a.lastCode}
}

func (a *application) currentConfig() core.Config {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.config
}

func (a *application) isCurrentGeneration(gen uint64) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.gen == gen
}

// newGeneration invalidates all callbacks from the previous listener and stops
// it before a new configuration is applied.
func (a *application) newGeneration() uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.gen++
	if a.workerCancel != nil {
		a.workerCancel()
		a.workerCancel = nil
	}
	if a.listener != nil {
		_ = a.listener.Close()
		a.listener = nil
	}
	return a.gen
}

// installListener ties an HTTP listener to the current generation. Replacing
// the configuration closes the old listener synchronously so the same port can
// be bound again immediately.
func (a *application) installListener(gen uint64, ln net.Listener, cancel context.CancelFunc) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.gen != gen {
		cancel()
		return false
	}
	a.workerCancel = cancel
	a.listener = ln
	return true
}

func (a *application) stopWorker() {
	_ = a.newGeneration()
}

func (a *application) setStatus(gen uint64, status, detail string) {
	a.mu.Lock()
	if gen != a.gen {
		a.mu.Unlock()
		return
	}
	a.status = status
	a.detail = detail
	a.mu.Unlock()
	postMessage(a.hwnd, wmRefresh, 0, 0)
}

func (a *application) setLastCode(gen uint64, code string) {
	a.mu.Lock()
	if gen != a.gen {
		a.mu.Unlock()
		return
	}
	a.lastCode = code
	a.mu.Unlock()
	postMessage(a.hwnd, wmRefresh, 0, 0)
}

func (a *application) loadConfig() (core.Config, error) {
	if _, err := os.Stat(a.cfgPath); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return core.Config{}, err
		}
		if err := os.WriteFile(a.cfgPath, core.ExampleConfig(), 0o600); err != nil {
			return core.Config{}, fmt.Errorf("无法创建 config.json：%w", err)
		}
	}
	cfg, err := core.LoadConfig(a.cfgPath)
	if err != nil {
		return core.Config{}, err
	}
	return cfg, nil
}

func (a *application) reloadConfig(notify bool) {
	cfg, err := a.loadConfig()
	gen := a.newGeneration()
	if err != nil {
		a.logf("配置错误：%v", err)
		a.setStatus(gen, "配置错误", err.Error())
		if notify {
			body := "配置有误：" + err.Error() + "\n右键托盘图标 → 设置…。"
			a.enqueueToast(toastRequest{Title: "mail-hub 通知 需要配置", Body: body})
		}
		return
	}
	a.mu.Lock()
	a.config = cfg
	a.mu.Unlock()
	a.startServer(gen, cfg, notify)
}

// handleNotice is called from the HTTP server goroutine for every validated
// push. It only touches thread-safe state and the toast queue.
func (a *application) handleNotice(gen uint64, n core.Notice) {
	if !a.isCurrentGeneration(gen) {
		return
	}
	if n.Code != "" {
		a.setLastCode(gen, n.Code)
	}
	a.logf("收到推送：code=%t title=%q", n.Code != "", n.Title)
	a.enqueueToast(toastRequest{Title: n.Title, Body: n.Body, Code: n.Code})
}

func (a *application) enqueueToast(req toastRequest) {
	select {
	case a.toastCh <- req:
	default:
		a.logf("通知队列已满，丢弃一条通知")
	}
}

func (a *application) logf(format string, args ...any) {
	if a.logPath == "" {
		return
	}
	a.logMu.Lock()
	defer a.logMu.Unlock()
	if st, err := os.Stat(a.logPath); err == nil && st.Size() > 1<<20 {
		_ = os.Rename(a.logPath, a.logPath+".old")
	}
	file, err := os.OpenFile(a.logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer file.Close()
	line := time.Now().Format("2006-01-02 15:04:05") + " " + fmt.Sprintf(format, args...) + "\n"
	_, _ = file.WriteString(line)
}

func showFatal(title, message string) {
	showMessageBox(0, title, message, windows.MB_OK|windows.MB_ICONERROR)
}

func showMessageBox(owner windows.HWND, title, message string, flags uint32) {
	t, _ := windows.UTF16PtrFromString(title)
	m, _ := windows.UTF16PtrFromString(message)
	_, _ = windows.MessageBox(owner, m, t, flags)
}

func (a *application) showMessage(owner windows.HWND, title, message string, flags uint32) {
	a.logf("%s：%s", title, message)
	showMessageBox(owner, title, message, flags)
}

func (a *application) showError(title, message string) {
	a.showMessage(0, title, message, windows.MB_OK|windows.MB_ICONERROR)
}
