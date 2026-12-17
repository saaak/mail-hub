package main

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"

	"mailhub/ntfy-win/internal/core"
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
	iconLarge        windows.Handle
	iconSmall        windows.Handle
	trayIcon         windows.Handle
	iconsOwned       bool
	trayAdded        bool

	mu           sync.Mutex
	gen          uint64
	workerCancel context.CancelFunc
	status       string
	detail       string
	lastCode     string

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

	mutexName, _ := windows.UTF16PtrFromString(`Local\MailhubNtfy`)
	mutex, err := windows.CreateMutex(nil, false, mutexName)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		if mutex != 0 {
			windows.CloseHandle(mutex)
		}
		return 0
	}
	if err != nil {
		showFatal("mail-hub ntfy 启动失败", fmt.Sprintf("无法创建单实例锁：%v", err))
		return 1
	}
	defer windows.CloseHandle(mutex)

	a, err := newApplication()
	if err != nil {
		showFatal("mail-hub ntfy 启动失败", err.Error())
		return 1
	}
	a.loadIcons()
	if err := a.initWindow(); err != nil {
		showFatal("mail-hub ntfy 启动失败", err.Error())
		return 1
	}

	if err := registerProtocol(a.exePath); err != nil {
		a.logf("注册 mailhubntfy 协议失败：%v", err)
	}
	if autostartEnabled() {
		// Keep the startup path current if the portable exe was moved.
		if err := setAutostart(a.exePath, true); err != nil {
			a.logf("刷新开机启动路径失败：%v", err)
		}
	}

	go a.toastLoop()
	a.reloadConfig(!fromAutostart)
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
		cfgPath:  filepath.Join(filepath.Dir(exePath), "config.json"),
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
	a.logf("启动 mailhub-ntfy %s（%s）", version, exePath)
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

func (a *application) isCurrentGeneration(gen uint64) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.gen == gen
}

// newGeneration invalidates all callbacks from the previous worker and cancels
// its subscription.
func (a *application) newGeneration() uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.gen++
	if a.workerCancel != nil {
		a.workerCancel()
		a.workerCancel = nil
	}
	return a.gen
}

func (a *application) setWorkerCancel(gen uint64, cancel context.CancelFunc) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.gen != gen {
		cancel()
		return false
	}
	a.workerCancel = cancel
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
			body := "右键托盘图标 → 打开配置，填写 mail-hub 里的 ntfy topic，保存后点“重新加载配置”。"
			if !strings.Contains(err.Error(), "topic 还没填写") {
				body = "配置文件有误：" + err.Error() + "\n右键托盘图标 → 打开配置。"
			}
			a.enqueueToast(toastRequest{Title: "mail-hub ntfy 需要配置", Body: body})
		}
		return
	}

	a.setStatus(gen, "正在连接…", "")
	ctx, cancel := context.WithCancel(a.ctx)
	if !a.setWorkerCancel(gen, cancel) {
		return
	}
	go a.runWorker(ctx, cfg, gen)
}

func (a *application) runWorker(ctx context.Context, cfg core.Config, gen uint64) {
	client := core.NewClient()
	backoff := time.Second
	since := strconv.FormatInt(time.Now().Unix(), 10)
	seen := make(map[string]struct{})
	var seenOrder []string

	for {
		if ctx.Err() != nil {
			return
		}
		a.setStatus(gen, "正在连接…", "")
		connected := false
		err := client.Subscribe(ctx, cfg, since, func() {
			connected = true
			backoff = time.Second
			a.setStatus(gen, "已连接", "")
		}, func(msg core.Message) {
			if msg.ID != "" {
				if _, ok := seen[msg.ID]; ok {
					return
				}
				seen[msg.ID] = struct{}{}
				seenOrder = append(seenOrder, msg.ID)
				if len(seenOrder) > 128 {
					delete(seen, seenOrder[0])
					seenOrder = seenOrder[1:]
				}
				since = msg.ID
			}
			a.handleMessage(gen, msg)
		})
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			err = errors.New("订阅流意外结束")
		}
		a.logf("ntfy 订阅中断：%v", err)
		a.setStatus(gen, "重连中…", err.Error())

		delay := backoff + time.Duration(rand.Int64N(int64(backoff/2)+1))
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if connected {
			backoff = time.Second
		}
		backoff *= 2
		if backoff > 60*time.Second {
			backoff = 60 * time.Second
		}
	}
}

func (a *application) handleMessage(gen uint64, msg core.Message) {
	if !a.isCurrentGeneration(gen) {
		return
	}
	code := core.CodeFromMessage(msg.Title, msg.Message)
	if code != "" {
		a.setLastCode(gen, code)
	}
	title := strings.TrimSpace(msg.Title)
	if title == "" {
		if code != "" {
			title = "验证码 " + code
		} else {
			title = "mail-hub 通知"
		}
	}
	body := core.ContextFromMessage(msg.Message)
	if body == "" {
		if code != "" {
			body = "点击此通知，或点“复制验证码”写入剪贴板。"
		} else {
			body = "收到一条 mail-hub 通知。"
		}
	}
	a.logf("收到消息 id=%s code=%t", msg.ID, code != "")
	a.enqueueToast(toastRequest{Title: title, Body: body, Code: code})
}

func (a *application) enqueueToast(req toastRequest) {
	select {
	case a.toastCh <- req:
	default:
		a.logf("通知队列已满，丢弃一条通知")
	}
}

func (a *application) openConfig() {
	if _, err := os.Stat(a.cfgPath); errors.Is(err, os.ErrNotExist) {
		if err := os.WriteFile(a.cfgPath, core.ExampleConfig(), 0o600); err != nil {
			a.logf("创建 config.json 失败：%v", err)
			a.enqueueToast(toastRequest{Title: "无法打开配置", Body: "无法创建 config.json：" + err.Error()})
			return
		}
	}
	cmd := exec.Command("notepad.exe", a.cfgPath)
	if err := cmd.Start(); err != nil {
		a.logf("打开配置失败：%v", err)
		a.enqueueToast(toastRequest{Title: "无法打开配置", Body: err.Error()})
		return
	}
	go func() { _ = cmd.Wait() }()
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
	t, _ := windows.UTF16PtrFromString(title)
	m, _ := windows.UTF16PtrFromString(message)
	_, _ = windows.MessageBox(0, m, t, windows.MB_OK|windows.MB_ICONERROR)
}
