# mail-hub 通知 · Windows 托盘验证码客户端

一个只做一件事的 Windows 客户端：在本机开一个局域网接收端口，等 mail-hub **直接**把验证码推过来，
收到后弹出 Windows 原生通知，通知上带「复制验证码」按钮。不依赖 ntfy 或任何外部服务，mail-hub
和 Windows 在同一局域网就能用。单个 exe，约 6.4 MB，除系统自带的 Windows PowerShell 外不需要
任何运行环境。

目标平台是 **x86（32 位）Windows 10 / 11**；32 位 exe 也能在 64 位 Windows 上直接运行。

## 功能

- 后台运行，只在通知区域显示图标；没有窗口、没有控制台。
- 手动启动时弹出「连接信息」窗口，直接显示本机的**推送地址**、**访问令牌**和监听端口，可一键复制；
  把这两项填进 mail-hub 的「Windows 桌面（局域网直推）」渠道即可。
- 内置本地 HTTP 接收服务（默认端口 `18025`），只接受带 `Authorization: Bearer <令牌>` 的推送。
- 收到验证码时弹出原生 Toast；通知上有一个「复制验证码」按钮，点击调用 Win32 剪贴板 API。
- 托盘菜单可打开设置（改端口、换令牌）、复制最近一次验证码、开关「开机启动」、退出。
- 托盘图标丢失后自动恢复（Explorer 重启、开机时任务栏尚未就绪）。

## 构建

构建在 Docker 里完成，宿主机不需要 Go：

```sh
cd mail-hub/clients/win-notify
make build
# 产物：dist/mailhub-notify.exe
```

等价命令：

```sh
docker build --build-arg VERSION=0.3.0 --target export \
  --output type=local,dest=dist .
```

`GOOS=windows GOARCH=386`、`CGO_ENABLED=0`。图标、版本信息和 GUI manifest 由
`go-winres` 写入 exe；PE 只依赖系统 DLL。网络受限时可以用
`make build GOPROXY=https://goproxy.cn,direct` 指定 Go 模块代理。

## 使用

1. 双击 `mailhub-notify.exe`，窗口显示：

   | 窗口里的项 | 填到哪里 |
   |---|---|
   | 本机推送地址，如 `http://192.168.1.23:18025` | mail-hub「渠道」页 → 类型「Windows 桌面（局域网直推）」→ 本机推送地址 |
   | 访问令牌 | 同一个渠道的「访问令牌」 |

   窗口里「复制地址」「复制令牌」按钮可以直接复制。电脑有多块网卡时会列出多个地址，填你电脑
   在局域网里的那个 IP（通常是 `192.168.x.x`）。如果启动时没看到窗口，右键托盘图标 → **设置…**。

2. 在 mail-hub 网页的「渠道」页新增渠道，类型选 **Windows 桌面（局域网直推）**，填好上面两项，
   保存后点「测试」。客户端会弹一条测试通知，说明链路通了。再回到「邮箱」页（或内网捕获卡片）
   把这个渠道勾选上。

3. 之后 mail-hub 抽到验证码会直接 POST 到这台 Windows 电脑，客户端弹通知；点通知或「复制验证码」
   按钮即把验证码写入剪贴板。

设置窗口里还可以改监听端口或点「重新生成令牌」。保存后立即重启监听并生效；**换了令牌或端口，
mail-hub 渠道里的地址/令牌要同步改**，否则推送会失败。

配置和开机启动状态由客户端自己维护，不需要手动编辑 `config.json`。exe 可以放在任意目录运行。

### 防火墙

第一次监听端口时，Windows 安全中心可能弹出「Windows 防火墙已阻止此应用的某些功能」。勾选
**专用网络** 并点「允许访问」。如果当时点了取消，之后推送会失败，需要手动给 `mailhub-notify.exe`
或 TCP `18025` 端口放行专用网络的入站连接。

这个端口只建议在局域网里用，**不要把这个端口映射到公网**。客户端没有 TLS；令牌用于阻止局域网里
的误投和随手投递，不是为公网暴露设计的。

### 通知上的按钮

收到 mail-hub 的验证码时，通知标题是 mail-hub 发来的标题（如 `123456 · 登录`），正文是用途/来源
等信息。通知上的按钮和通知本体都会调用：

```
mailhubnotify://copy?code=123456&k=<本次安装的随机密钥>
```

系统会启动同一个 exe；它不创建托盘实例，只把验证码写进剪贴板然后退出。`mailhubnotify` 协议和
按键都注册在当前用户的注册表里，不需要管理员权限。

验证码通知使用固定的 Tag/Group，Action Center 里只保留最新一条验证码，避免旧验证码越堆越多。

## 协议

mail-hub 的 `windows` 渠道把推送 POST 到客户端：

```
POST http://<本机推送地址>/notify
Authorization: Bearer <访问令牌>
Content-Type: application/json
```

```json
{
  "event": "verification_code",
  "code": "123456",
  "title": "123456 · 登录",
  "body": "用途: 登录\n来源: Gmail",
  "purpose": "登录",
  "subject": "登录验证",
  "from": "noreply@example.com",
  "account": "Gmail",
  "message_id": 7,
  "time": "2026-01-01T00:00:00Z",
  "url": "http://nas:8025/?msg=7"
}
```

成功返回 `{"ok":true}`；令牌不对返回 401，方法不对返回 405，内容过大返回 413。`GET /ping`
不需要令牌，返回 `{"ok":true,"app":"mail-hub notify"}`，用来确认网络能通。

## 测试

```sh
make test        # 纯 Go 单元测试：配置、验证码解析、令牌鉴权、推送解析、Toast XML
make vet         # GOOS=windows GOARCH=386 go vet
```

客户端运行起来后，也可以直接从 NAS 上验证：

```sh
curl -s http://192.168.1.23:18025/ping
curl -s -H "Authorization: Bearer <访问令牌>" \
     -H 'Content-Type: application/json' \
     -d '{"code":"123456","title":"123456 · 登录","body":"用途: 登录"}' \
     http://192.168.1.23:18025/notify
```

## 工作方式与边界

- 客户端只监听局域网，不会主动连接 mail-hub；mail-hub 挂掉或客户端没开时推送会失败并记在
  mail-hub 的推送日志里，恢复后新验证码照常推送。
- 原生通知由 Windows Runtime 的 `ToastNotificationManager` 发出。为了不引入 .NET 或 Go 的
  COM 绑定，客户端调用系统自带的 `powershell.exe` 来提交已经拼好的 Toast XML；不需要安装
  Python、Node.js、Go 或任何第三方运行时。PowerShell 只负责显示通知，监听/剪贴板/托盘都在
  Go 里完成。
- 如果企业组策略禁止 PowerShell（包括 `-ExecutionPolicy Bypass`）或禁用了通知，Toast 会失败，
  原因写入 `%LOCALAPPDATA%\mailhub-notify\client.log`。
- exe 未签名，第一次运行可能被 SmartScreen 提示；选择「仍要运行」即可。
- 客户端不保存邮件正文，也不会把验证码写到磁盘；日志只记录连接状态、端口和错误信息，不主动
  写入验证码内容和令牌。

## 文件位置

| 内容 | 位置 |
|---|---|
| 配置（端口、访问令牌） | `%LOCALAPPDATA%\mailhub-notify\config.json` |
| 日志 | `%LOCALAPPDATA%\mailhub-notify\client.log` |
| 通知用图标、协议随机密钥 | `%LOCALAPPDATA%\mailhub-notify\` |
| 监听端口 | TCP `18025`（默认，可在设置窗口改） |
| 开机启动 | `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` 的 `MailhubNotify` |
| 协议 | `HKCU\Software\Classes\mailhubnotify` |

## 源码结构

```
main_windows.go       进程入口、单实例、配置加载、通知处理、状态
server_windows.go     本地 HTTP 接收服务、局域网地址枚举
settings_windows.go   连接信息/设置窗口（地址、令牌、端口、复制）
tray_windows.go       隐藏窗口、Shell_NotifyIcon、托盘菜单
toast_windows.go      调用 PowerShell 显示 Toast
clipboard_windows.go  Win32 剪贴板
protocol_windows.go   Toast 的 mailhubnotify:// 激活处理
autostart_windows.go  开机启动与协议注册
winapi_windows.go     Win32 常量、结构体、API 封装
internal/core/        配置、验证码解析、推送解析/鉴权、Toast XML/脚本（可单元测试）
```
