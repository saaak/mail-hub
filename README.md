# MailHub · 极简邮箱客户端

极简邮箱客户端，主要用于浏览邮件，同时支持提取验证码并推送，支持 Bark、ntfy、Webhook、Windows 桌面等多种推送方式。

![MailHub 收件箱](docs/screenshot.png)

一个常驻的 Go 服务，把多个外部邮箱（IMAP）和 NAS 内网服务发出的邮件集中起来：

1. **邮箱管理**：多个 IMAP 账号，页面里增删改、测试连接、查看最近拉取与错误。
2. **验证码抽取**：先走规则（关键词 + 验证码形状，自动避开 URL / 邮箱里的 token），
   规则拿不准或没命中时再调 AI 模型（OpenAI 兼容接口，可接本机或自建的模型服务）。
   模型返回的验证码必须真的出现在邮件里，否则丢弃。
3. **推送**：Bark、ntfy、通用 Webhook、Windows 桌面（局域网直推）。每个邮箱可以同时路由到多个渠道，一个渠道也可以
   被多个邮箱共用。通知标题就是验证码（Bark 另带 `copy` / `autoCopy`，点通知或收到即复制；
   ntfy 正文第一行是单独一行的验证码，方便长按复制）。
4. **内网邮件捕获**：内建一个不需要注册、不校验凭据的 SMTP 收件服务器（默认 `:1025`），
   收下 Gitea、青龙这类 NAS 内部服务发的邮件，和 IMAP 邮件走同一条抽取/推送管道，界面里一起看。

收件箱是三栏布局：左侧邮箱列表（全部 / 内网捕获 / 各 IMAP 邮箱）筛选，中间邮件列表，
右侧阅读窗（验证码、复制、HTML、原文、删除都在这里）。有验证码的邮件在列表里带一个圆形复制按钮，
点一下直接复制验证码，不用先打开邮件；通过局域网 http 打开页面时浏览器不提供
`navigator.clipboard`，会自动退回 textarea 复制。

架构是一条管道两个入口：

```
IMAP 拉取（外部邮箱） ─┐
                       ├─→ 消息入库(SQLite) → 规则/AI 抽取 → 渠道推送
内建 SMTP（内网服务） ─┘                         ↘ 网页查看/搜索/删除
```

## 快速开始

```sh
cp config.example.yaml config.yaml      # 按需修改
make build                             # 容器内 go build → dist/mailhub（主机不需要 Go）
./dist/mailhub -config config.yaml
```

打开 `http://<NAS>:8025`，先在「渠道」页加 Bark / ntfy / Windows 桌面并点测试，再在「邮箱」页加 IMAP 账号，
勾选推送到哪个渠道。

### 邮箱类型预设

新增邮箱时先选「邮箱类型」，会自动填好服务器、端口、加密方式和密码提示：

| 类型 | IMAP 服务器 | 密码/授权码填什么 |
|---|---|---|
| Gmail / Google 账号 | `imap.gmail.com:993` + `tls` | 应用专用密码（需先开两步验证，在 <https://myaccount.google.com/apppasswords> 生成；Gmail 设置里确认 IMAP 已开启） |
| QQ 邮箱 | `imap.qq.com:993` + `tls` | 授权码（网页版 设置 → 账户 → 开启 IMAP/SMTP 服务后获取） |
| 网易 163 / 126 | `imap.163.com` / `imap.126.com`，993 + `tls` | 授权码（网页版 设置 → POP3/SMTP/IMAP → 开启 IMAP/SMTP 并新增授权密码） |
| iCloud 邮件 | `imap.mail.me.com:993` + `tls` | App 专用密码（Apple ID 开启两步验证后生成） |
| Outlook / Hotmail | `outlook.office365.com:993` + `tls` | 应用密码；微软逐步要求 OAuth，填入后测试失败说明该账号不能再用密码方式读 IMAP |
| 自定义 | 手填 | 一般是完整邮箱地址 + 授权码/应用专用密码 |

Gmail 不需要 Google Cloud / OAuth；Workspace 账号可能被管理员禁用应用密码，普通个人账号可用。
预设只负责预填，字段仍可手改。

### 出站代理

服务器所在网络访问不到 Gmail 时，在网页「设置」页填写出站代理，保存后立即生效，已连接的邮箱会
自动重连：

- 支持 `http://`、`https://`、`socks5://`，例如 Clash / mihomo 的混合端口
  `http://127.0.0.1:7890`。
- 留空表示直连。
- 「测试连接 Gmail」会实际连接 `imap.gmail.com:993`，可以先验证代理通不通再保存。
- 代理同时作用于 IMAP 收信、AI 抽取接口和 Bark / ntfy / Webhook 推送。Windows 桌面渠道直连局域网
  里的 Windows 电脑，不走代理。

也可以在 `config.yaml` 里用 `proxy.url` 给出默认值；网页「设置」里保存的值会覆盖它。

### 内网捕获怎么用

内网捕获不是 IMAP 邮箱，不用新建账号，也不用登录。它是一个常驻的 SMTP 收件口：局域网里
任何服务把邮件投到 NAS 的 `1025` 端口，mail-hub 就会收下，统一记在「内网捕获」这个收件箱里。

1. 打开「邮箱」页，最上方是「内网捕获」卡片，上面有当前实际的 SMTP 地址（`NAS 地址:1025`）。
   服务部署时如果改过 `smtp.listen`，以卡片上显示的为准。
2. 在要发信的服务里配置 SMTP：

   | 配置项 | 填什么 |
   |---|---|
   | SMTP 服务器 | 卡片上的地址，如 `nas.local:1025` |
   | 端口 | 默认 `1025` |
   | 加密 / SSL / TLS / STARTTLS | 关闭 |
   | 用户名、密码 | 随便填，或者留空 |
   | 发件人、收件人 | 任意邮箱地址 |

3. 发一封测试邮件。到「收件箱」页，左侧选「内网捕获」就能看到；有验证码的邮件会在列表里
   直接显示，点复制按钮即可复制。
4. 要自动推送验证码：先在「渠道」页建好 Bark / ntfy / Webhook / Windows 桌面，再回到「邮箱」页，在
   「内网捕获」卡片底部勾选要推送的渠道，勾选即保存。

Gitea、青龙等凡是支持自定义 SMTP 的服务都适用：把主机指向 NAS，端口填 1025，关掉 TLS，
凭据留空或随便填。不需要为它注册邮箱，也不用配收件地址。

注意：

- 所有内网邮件都会进同一个「内网捕获」收件箱，不按收件地址区分。
- `1025` 不校验凭据、不加密，只适合局域网内部使用，**不要把这个端口映射到公网**。
- 它只负责收信，不能对外发信，也不是临时邮箱。外网服务发来的邮件请用 IMAP 邮箱接收。
- 服务关闭时卡片会提示「内网捕获未启用」，此时检查配置里的 `smtp.enabled` 和 `smtp.listen`。

### 实时性

每个启用的邮箱保持一条 IMAP 常驻连接：登录后先补齐 UID 游标之后的邮件，然后进入 **IDLE**，
服务器推送 `EXISTS` 就立刻取信、抽取、推送（秒级，不再等 60 秒轮询）。连接会由客户端自动续期，
并每隔 `poll_interval_sec`（最低按 60 秒）做一次兜底检查。服务器不支持 IDLE 时，同一套代码退回
按 `poll_interval_sec` 轮询。断线后按 2 秒起、最长 60 秒的退避自动重连，失败原因写在邮箱卡片的「最近错误」。

### 首次拉取

新邮箱的**第一次**轮询只记录当前 UID 基线，不补推历史邮件；之后只处理 UID 游标之后的新邮件。
这是为了避免加完邮箱就被几十条旧验证码轰炸。改了服务器地址/用户名/文件夹会重置基线。

### AI 模型

规则提取不需要任何配置。AI 提取默认关闭，只在规则没命中或拿不准时才会调用；可以在网页
「设置」页的「AI 辅助提取」里配置，保存后立即生效：

- 接口必须是 **OpenAI 兼容**的 `/chat/completions`，地址一般以 `/v1` 结尾，程序会自动请求
  `<地址>/chat/completions`。
- 填写模型名称和 API Key（本地接口可留空）即可。
- 网页设置的值存在 SQLite 里，优先于 `config.yaml` 的 `ai.*`。

也可以继续用配置文件：

```yaml
ai:
  enabled: true
  base_url: "http://127.0.0.1:8317/v1"   # 任何 OpenAI 兼容端点
  api_key: ""
  model: "gemini-2.5-flash"
```

调用失败会记日志，但不会影响规则命中时的推送。提示词要求只返回
`{"is_code","code","purpose","confidence"}` 的 JSON。

### 渠道配置

管理页按类型给出表单，存储为 JSON：

| 类型 | 关键字段 |
|---|---|
| `bark` | `device_key`（必填）、`server_url`、`group`、`level`（默认 `timeSensitive`）、`sound`、`icon`、`url`、`auto_copy` |
| `ntfy` | `topic`（必填）、`server_url`（默认 `https://ntfy.sh`）、`token`、`priority`（1–5，默认 4）、`tags`、`click` |
| `windows` | `url`（Windows 客户端显示的「本机推送地址」）、`token`（客户端显示的「访问令牌」） |
| `webhook` | `url`（必填）、`method`、`headers`、`content_type`、`body_template` |

Bark 的 **Device Key 是 Bark App 首页「测试 URL」里的那串 key**（`https://api.day.app/<key>/…`），
不是 64 位设备令牌；如果 App 里改过服务器地址，渠道里的 `server_url` 也要填同一个地址。
`server_url` 连不上（TLS 被重置/超时）时，可以换 ntfy，或在 NAS 自建 Bark 服务器。

Bark 通知只显示两样东西：**标题是验证码，正文是邮件主题**，不带点击跳转链接。
`copy` 固定为验证码本身，所以长按通知点「复制」或下拉通知，复制到的就是验证码，不会带整段正文。
Bark 没有「点一下通知直接写入剪贴板」的接口：`action=alert`（默认）是点击打开 App 并弹出复制/分享，
`action=none` 是点击只打开 App；两者都不跳网页。`auto_copy`（autoCopy）在 iOS 14.5+ 收到通知时
可能不会自动写剪贴板，需要下拉/左滑通知或点复制按钮才生效。

Webhook 默认发送 JSON：

```json
{"event":"verification_code","code":"123456","title":"验证码 123456","body":"...",
 "purpose":"登录","subject":"...","from":"...","account":"...","message_id":1,
 "time":"2026-01-01T00:00:00Z","url":"http://nas:8025/?msg=1"}
```

`body_template` 非空时按模板发送，可用占位符：`{{code}} {{title}} {{body}} {{subject}}
{{from}} {{account}} {{purpose}} {{time}} {{message_id}} {{url}}`。

### Windows 托盘客户端（局域网直推）

`clients/win-notify/` 是一个 x86 Windows 托盘客户端：在 Windows 电脑上开一个本地接收端口，
由 mail-hub 直接推送验证码过来，不依赖 ntfy 等外部服务。收到后弹 Windows 原生通知，通知上带
「复制验证码」按钮（调用 Win32 剪贴板 API），支持通知区域常驻和开机启动。单个 exe，不依赖
Python / Node.js / Go 运行环境。

用法：在 Windows 上双击 exe，窗口会显示本机的「推送地址」（如 `http://192.168.1.23:18025`）
和「访问令牌」；在 mail-hub 的「渠道」页新增类型 **Windows 桌面（局域网直推）**，把这两项填进去，
点「测试」客户端会弹通知，再在邮箱页勾选这个渠道即可。客户端和 mail-hub 需在同一局域网，
首次监听要允许 Windows 防火墙的「专用网络」。配置存在 `%LOCALAPPDATA%\mailhub-notify\config.json`，
由客户端自己维护，不需要手改。构建和说明见
[clients/win-notify/README.md](clients/win-notify/README.md)。

## 端口与数据

| 项目 | 默认值 |
|---|---|
| Web UI | `:8025` |
| 内网 SMTP 捕获 | `:1025`（AUTH 任意凭据，无 TLS，仅内网） |
| 数据库 | `storage.path`，默认 `/app/data/mailhub.db`（SQLite，WAL） |
| 数据保留 | `storage.retain_messages`，默认 3000 封，超出删最旧 |

设置 `storage.secret`（或环境变量 `MAILHUB_SECRET`）后，邮箱密码/授权码以 AES-256-GCM
加密存储；不设置则是 SQLite 明文。`/healthz` 总是免鉴权，返回 `version`（用于核对部署提交号）。

## API 摘要

页面用到的接口都在 `/api` 下，JSON 进 JSON 出：

- `GET/POST /api/accounts`，`PUT/DELETE /api/accounts/{id}`，`POST /api/accounts/{id}/test`，`POST /api/accounts/test`
- `GET /api/capture`（内网捕获的监听地址、端口、是否启用）
- `GET/PUT /api/settings`（出站代理），`POST /api/settings/test`（测试连接 Gmail）
- `GET/POST /api/channels`，`PUT/DELETE /api/channels/{id}`，`POST /api/channels/{id}/test`
- `GET/PUT /api/routes/{account}`　（`account=0` 是内网捕获）
- `GET /api/messages?source=&q=&limit=&offset=`，`GET/DELETE /api/messages/{id}`
- `GET /api/messages/{id}/html`　（去脚本/远程内容，CSP 禁止外部加载，UI 用沙箱 iframe 显示）
- `GET /api/messages/{id}/raw`，`POST /api/messages/{id}/repush`

## 构建与部署

`make verify`（容器内 vet + test）、`make cross`（amd64/arm64 静态二进制）、`make docker-build`。

`make docker-build` 生成 `mail-hub:latest`。运行时需要挂载配置文件和数据库目录，并暴露
Web 端口（默认 8025）与内网 SMTP 端口（默认 1025）：

```sh
docker run -d --name mail-hub --restart unless-stopped \
  -v /path/to/config.yaml:/app/config.yaml:ro \
  -v /path/to/data:/app/data \
  -p 8025:8025 -p 1025:1025 \
  mail-hub:latest
```

`config.yaml` 里把 `storage.path` 指向 `/app/data/mailhub.db` 即可。要启用出站代理或
任意自定义的监听地址，按 `config.example.yaml` 修改后重建容器。

### 飞牛 fnOS 应用包（fPK）

也可以把 mail-hub 打成 fnOS 原生应用，包里直接带 Go 二进制，不依赖 Docker：

```sh
make fpk                    # 生成 x86 / arm 两个包到 dist/fnos/
make fpk FPK_VERSION=1.2.0  # 指定应用版本
make fpk SIGN=1             # 用已导入的开发者证书签名（上架用）
```

产物是 `dist/fnos/mail-hub_<version>_x86.fpk` 和 `..._arm.fpk`，在应用中心手动安装即可。
首次启动会在数据共享目录 `mail-hub/data` 里自动生成 `config.yaml` 和 `mailhub.db`
（随机 `storage.secret` 加密邮箱密码），Web 端口 `8025`、内网 SMTP 端口 `1025`，桌面入口默认
只对管理员可见。应用名默认 `mail-hub`；如果已安装同名旧包，先卸载或用
`make fpk APPNAME=...` 换名。打包细节和运行时约定见
[packaging/fnos/README.md](packaging/fnos/README.md)。
