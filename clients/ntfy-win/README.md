# mail-hub ntfy · Windows 托盘验证码客户端

一个只做一件事的 Windows 客户端：订阅 mail-hub 的 ntfy 渠道，收到验证码后在系统托盘常驻，
弹出 Windows 原生通知，通知上带「复制验证码」按钮。点击按钮（或通知本身）通过 Win32
剪贴板 API 写入验证码。

目标平台是 **x86（32 位）Windows 10 / 11**；32 位 exe 也能在 64 位 Windows 上直接运行。
单个 exe 约 6.4 MB，除系统自带的 Windows PowerShell 外不需要任何运行环境。

## 功能

- 后台运行，只在通知区域显示图标；没有窗口、没有控制台。
- 自动连接 ntfy 的 JSON 流；断线后按 1 秒到 60 秒的退避重连。
- 收到验证码时弹出原生 Toast；通知上有一个「复制验证码」按钮。
- 点击按钮调用 Win32 剪贴板 API（`OpenClipboard` / `SetClipboardData`）。
- 托盘菜单可打开配置、重新加载配置、开关「开机启动」、复制最近一次验证码、退出。
- 托盘图标丢失后自动恢复（Explorer 重启、开机时任务栏尚未就绪）。

## 构建

构建在 Docker 里完成，宿主机不需要 Go：

```sh
cd mail-hub/clients/ntfy-win
make build
# 产物：dist/mailhub-ntfy.exe
```

等价命令：

```sh
docker build --build-arg VERSION=0.1.0 --target export \
  --output type=local,dest=dist .
```

`GOOS=windows GOARCH=386`、`CGO_ENABLED=0`。图标、版本信息和 GUI manifest 由
`go-winres` 写入 exe；PE 只依赖 `kernel32.dll`。

## 配置

把 `mailhub-ntfy.exe` 放到一个固定目录（例如 `C:\Tools\mailhub-ntfy\`）再运行。
第一次启动会在 exe 同级目录生成 `config.json`：

```json
{
  "server_url": "https://ntfy.sh",
  "topic": "",
  "token": ""
}
```

填上 mail-hub 里 ntfy 渠道的值：

| 字段 | 对应 mail-hub 的 ntfy 渠道配置 |
|---|---|
| `server_url` | `server_url`，默认 `https://ntfy.sh` |
| `topic` | `topic`（必填） |
| `token` | `token`，没有就留空 |

直接把 mail-hub 渠道配置的 JSON 整段粘贴进来也可以，多出来的 `priority`、`tags`、`click`
等字段会被忽略。

保存后，右键托盘图标 → **重新加载配置**。也可以用托盘菜单的 **打开配置** 让 Notepad 打开
`config.json`；双开 exe 不会出现第二个托盘图标。

如果使用带访问控制的 ntfy 服务器，`token` 会以 `Authorization: Bearer <token>` 发送。

## 使用

1. 双击 exe，托盘出现信封图标。
2. 右键图标：
   - `状态：已连接`（出错时这里会显示原因）
   - `复制最近验证码（123456）`
   - `打开配置`
   - `重新加载配置`
   - `开机启动`（可勾选，写入 `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`）
   - `退出`
3. 双击托盘图标：有最近验证码就复制它，否则打开配置。

收到 mail-hub 的验证码时，通知标题是 mail-hub 发来的 `title`（如 `123456 · 登录`），正文是
验证码下面的用途/来源等行。通知上的按钮和通知本体都会调用：

```
mailhubntfy://copy?code=123456&k=<本次安装的随机密钥>
```

系统会启动同一个 exe；它不创建托盘实例，只把验证码写进剪贴板然后退出。`mailhubntfy`
协议和按键都注册在当前用户的注册表里，不需要管理员权限。

验证码通知使用固定的 Tag/Group，Action Center 里只保留最新一条验证码，避免旧验证码越堆越多。

## 测试

```sh
make test        # 纯 Go 单元测试：配置、验证码解析、ntfy 订阅、Toast XML、PowerShell 编码
make vet         # GOOS=windows GOARCH=386 go vet
```

不用等真实邮件，可以直接往自己的 topic 发一条：

```sh
curl -H "Title: 123456 · 登录" \
     -d $'123456\n用途: 登录\n来源: 测试' \
     https://ntfy.sh/<topic>
```

需要 token 时加上 `-H "Authorization: Bearer <token>"`。

## 工作方式与边界

- 订阅地址是 `<server_url>/<topic>/json`，请求头 `Accept: application/json`。
- 每次启动从当前时间开始订阅，不补发启动前的历史通知。断线重连时优先用最后收到的消息 ID
  作为 `since`，重连期间的缓存消息会补上，并按 ID 去重。
- ntfy 约每 45 秒发一次 keepalive；客户端超过 90 秒没读到任何数据就主动断开重连，
  用来处理休眠、换网后 TCP 连接看似还在但已经死掉的情况。
- 原生通知由 Windows Runtime 的 `ToastNotificationManager` 发出。为了不引入 .NET 或 Go 的
  COM 绑定，客户端调用系统自带的 `powershell.exe` 来提交已经拼好的 Toast XML；不需要安装
  Python、Node.js、Go 或任何第三方运行时。PowerShell 只负责显示通知，订阅/剪贴板/托盘
  都在 Go 里完成。
- 如果企业组策略禁止 PowerShell（包括 `-ExecutionPolicy Bypass`）或禁用了通知，Toast 会失败，
  原因写入 `%LOCALAPPDATA%\mailhub-ntfy\client.log`。
- exe 未签名，第一次运行可能被 SmartScreen 提示；选择「仍要运行」即可。
- 本客户端只负责接收 ntfy 通知，不保存邮件正文，也不会把验证码写到磁盘；日志只记录连接状态、
  消息 ID 和错误信息，不主动写入验证码内容和 token。

## 文件位置

| 内容 | 位置 |
|---|---|
| 配置 | exe 同级目录的 `config.json` |
| 日志 | `%LOCALAPPDATA%\mailhub-ntfy\client.log` |
| 通知用图标、协议随机密钥 | `%LOCALAPPDATA%\mailhub-ntfy\` |
| 开机启动 | `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` 的 `MailhubNtfy` |
| 协议 | `HKCU\Software\Classes\mailhubntfy` |

## 源码结构

```
main_windows.go       进程入口、单实例、配置加载、重连循环、状态
tray_windows.go       隐藏窗口、Shell_NotifyIcon、托盘菜单
toast_windows.go      调用 PowerShell 显示 Toast
clipboard_windows.go  Win32 剪贴板
protocol_windows.go   Toast 的 mailhubntfy:// 激活处理
autostart_windows.go  开机启动与协议注册
winapi_windows.go     Win32 常量、结构体、API 封装
internal/core/        配置、验证码解析、ntfy 订阅、Toast XML/脚本（可单元测试）
```
