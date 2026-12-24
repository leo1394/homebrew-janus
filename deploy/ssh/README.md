# Ubuntu 上的 Janus SSH

支持 Ubuntu 24.04 的 amd64 与 arm64，目标服务器需允许密码登录和交互式终端。请在自己的私密终端操作。不要向 Agent、聊天窗口或命令行参数提供密码。

## 安装与首次连接

在已核实来源的 Linux 发布包目录执行以下命令。已有旧版单独部署的机器也可以用新版安装包更新。安装、注册和修改凭据时，Janus 会请求管理员授权。日常连接只需要设备指定的审批。

```sh
bash install.sh
janus spawn developer@staging.example.com -p 22
```

将示例地址换成实际登录名和服务器。第一次注册时选择审批方式，核对目标账号及主机指纹。请向服务器管理员独立确认指纹。首次选择手机审批时按提示用 Janus Approval 扫码，已有配对会复用。然后输入并确认目标服务器密码。Janus 验证登录后保存设备，并申请打开第一个终端。拒绝终端申请不会撤销已经完成的登记。

登记和轮换均支持 `--input auto|gui|tty`。Ubuntu Server 或远程 SSH 会话默认使用当前私密终端，输入不回显。Ubuntu Desktop 在本机 Wayland 会话且已安装 Zenity 时默认弹窗。也可用 `janus spawn --input tty developer@staging.example.com` 或 `janus rotate --input tty ID` 指定终端。两次输入需在 180 秒内完成。管理员认证和主机指纹确认仍在交互终端进行。选择输入方式不会修改后续连接审批。

| 使用场景 | 选择 | 后续连接 |
| --- | --- | --- |
| 无桌面的服务器、Agent | 手机批准 `remote` | 在手机上确认来源和目标。首次私网配对需要主机和手机位于同一个 Tailscale 网络 |
| 本机桌面 | 本机认证 `local` | 在已登录的活动桌面上确认身份，无需手机 |
| 两种方式均须通过 | `both` | 先本机认证，再用手机批准 |
| 允许任选一种 | `either` | 默认使用手机。用 `janus connect --local-ssh ID` 选择桌面 |

手机申请有效期 120 秒。暂不支持多人门限审批。授权失败不会自动改用另一种方式。首次使用私网手机配对时须能访问主机的 TCP 28443 端口。首次配对使用 Tailscale HTTPS 证书，签发前会提示主机域名将出现在公开的证书透明度日志。请先启用 MagicDNS 和 HTTPS。到期前 10 天内执行 `janus approval pair`，用原手机重新扫码，更新证书指纹。已有外部管理的配对沿用原有网络和证书管理方式。没有推送时打开 Janus Approval 查看待处理申请。

## 日常使用

```sh
janus devices
janus connect ID
janus approval show ID
janus approval set ID --mode remote
janus rotate ID
janus remove ID
janus upgrade
```

日常升级直接运行 `janus upgrade`。先确认升级计划，Janus 使用当前用户的网络与代理配置下载并验证所有组件，准备完成后才请求管理员授权。安装进程重新验签，安装和服务检查不依赖 GitHub。`--yes` 只跳过升级确认，管理员授权仍由系统处理。

用 `janus upgrade --check` 查询版本，或运行 `janus upgrade --diagnose` 检查下载链路。非交互任务可使用 `janus upgrade --download-only --output update.janus`，稍后在交互终端运行 `janus upgrade --offline update.janus`。文件必须来自匹配平台、架构和插件的签名发布包。

0.6.1 及更早版本仍使用旧升级流程。首次过渡时优先通过原渠道升级，旧客户端若提示 `run sudo janus upgrade on Ubuntu`，需要一次管理员授权。旧客户端不会识别新离线包。

将 ID 换为设备列表中的标识或名称。每个终端重新授权，最长 30 分钟，输入 exit 或在手机撤销后连接关闭。已有的独立后台任务可能继续运行。修改设备、升级或卸载前请先结束活动终端和审批。轮换会先验证候选密码，失败保留旧密码。删除会移除对应的 SSH 凭据和设备记录，无需手工修改配置。

## 管理员维护

- 构建使用 `make package-linux-ssh LINUX_ARCH=amd64` 或 `arm64`，产物在 `build/linux-ssh/<架构>/package/`。从仓库安装本地构建可执行 `bash install.sh --local build/linux-ssh/amd64/package`。发布包的旧版审批迁移选项仍保留，普通安装无需使用。
- SSH 服务随 CLI 一起安装。管理员操作管理设备白名单、每台设备独立的加密凭据和桌面策略。接入新手机时通过单独的配对进程建立信任，已有信任文件不完整时停止，避免替换原手机。备份和恢复需保护原主机密钥、设备记录和手机信任材料。
- 从旧版脚本部署迁移前保留原配置和加密凭据备份。若注册失败，可重新运行相同的 spawn 命令。如果服务初始化失败，确认系统服务正常运行后重新运行安装器。若服务器主机密钥发生变化，先独立核实新指纹，确认后移除旧设备再重新注册。
- 设备按 Linux 账号和准确的登录名、主机、端口绑定，同一 UID 的进程共享权限。给 Agent 单独分配非管理员账号，避免和桌面登录或管理员共享。管理员操作由本地系统授权控制，要求设备所有者具备相应管理权限。不要向 Agent 提供免认证的管理权限。
- 本适配器仅负责交互式 SSH，不接管数据库、IAM、A2X Agent 子系统或任意 OpenSSH 参数。已有审批通道同时只接受一个手机租约。桌面审批不支持无图形会话的远程终端。
