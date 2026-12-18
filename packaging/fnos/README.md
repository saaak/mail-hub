# 飞牛 fnOS 应用包（fPK）

把 mail-hub 打成原生 fnOS 应用：包里直接带 Go 静态二进制，不依赖 Docker，也不需要额外运行环境。
装好后在应用中心启动，桌面会出现 MailHub 入口。

## 打包

需要本机有 `fnpack`（飞牛应用开发工具）和 Docker（Go 交叉编译由仓库的 `make cross` 在容器里完成）。

```sh
make fpk                       # 默认版本 1.2.1，应用名 mail-hub
make fpk FPK_VERSION=1.2.1     # 指定版本
make fpk SIGN=1                # 用已导入的开发者证书签名（上架用）
make fpk APPNAME=mailhub       # 换应用名，避免和已安装的旧包冲突
```

产物在 `dist/fnos/`：

- `mail-hub_<version>_x86.fpk`：x86_64 设备
- `mail-hub_<version>_arm.fpk`：ARM64 设备

原生包按 `manifest.platform` 区分架构，所以两种架构分开打。`make fpk` 会先执行 `make cross`
生成 `dist/mailhub-linux-{amd64,arm64}` 再组装。

## 包内容

```
common/                     # 两个架构共用的包内容
  app/server/mailhub        # 打包时拷入的 Go 二进制
  app/server/config.yaml    # 首次启动的配置模板（带占位符）
  app/ui/                   # 桌面入口 + 图标
  cmd/main                  # 启停/状态脚本
  config/privilege          # 以包用户 mailhub 运行
  config/resource           # 声明数据共享目录 __APPNAME__/data
  ICON.PNG / ICON_256.PNG   # 应用中心图标
manifest.tpl                # 清单模板，build.sh 填入应用名/版本/平台
build.sh                    # 组装并调用 fnpack build
```

## 运行时行为

- 首次启动时，`cmd/main` 在数据共享目录生成 `config.yaml`：

  - `storage.path` 指向共享目录下的 `mailhub.db`
  - `storage.secret` 自动生成随机密钥（后续改掉会导致已保存的邮箱密码无法解密）
  - Web 监听 `8025`，内网 SMTP 捕获监听 `1025`
  - AI 提取（OpenAI 兼容接口）、出站代理可以直接在网页「设置」页修改，保存即生效；Basic 认证
    等其余配置仍可在文件管理器的 `MailHub 数据` 共享目录里修改 `config.yaml`，然后在应用中心
    停止再启动生效。

- 数据共享目录由 `config/resource` 声明为 `mail-hub/data`，运行时会通过
  `TRIM_DATA_SHARE_PATHS` 传给脚本。用户可以在文件管理器里看到它，直接备份 `mailhub.db` 和
  `config.yaml`。
- 应用以专用包用户 `mailhub` 运行；进程绑定 `8025`、`1025`。`manifest` 里声明了两个端口，
  启动前 fnOS 会检查占用（需要 fnOS 1.2.1200 及以上）。
- 桌面入口在 `app/ui/config`，默认只对管理员可见（`allUsers=false`）。mail-hub 默认没有登录鉴权，
  如需要给其他用户使用，先在 `config.yaml` 里设置 `server.auth_user/auth_pass`。
- `cmd/main` 启动后会等 2 秒确认进程还活着；失败时把日志尾部写进 `TRIM_TEMP_LOGFILE` 并返回非 0，
  方便应用中心显示失败原因。

## 安装

在飞牛 fnOS 应用中心选择手动安装 fPK，上传对应的架构包即可。未签名包（`SIGN=0`）会提示
"未签名，是否继续"，确认后可以安装；要上架应用商店，需要按[应用签名](https://developer.fnnas.com/docs/quick-started/app-signing/)
申请证书后执行 `make fpk SIGN=1` 重新打包。

> 如果 NAS 上已经运行着占用 `8025` / `1025` 的旧包装或容器（例如旧的 Docker 容器版），先停掉
> 或卸载它再启动本应用，否则端口检查会阻止启动；需要并存时用 `make fpk APPNAME=...` 换应用名，
> 并同步调整端口配置。
