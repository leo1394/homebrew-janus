# 远程授权插件 remote-approval

本机授权内置于 Janus Core。`mobile-devices` 是安装在 Mac 上的移动设备管理插件。`remote-approval` 是远程授权常驻服务插件，由 macOS LaunchAgent 或 Ubuntu systemd 启动。安装时沿用原设备身份、配对公钥、通知登记、通道策略和服务目录。已有配对无需重扫。更新私网地址、端口或 Relay origin 仍按原规则要求原手机重扫。

| 组件 | 职责 |
| --- | --- |
| Janus Core | 命令、设备策略、系统配置权限和安装校验。macOS 签名助手执行本机验证、手机验签与门限裁决 |
| Ubuntu janus-approval-core | 验证 Agent UID、目标库和只读范围，生成挑战，核验原手机签名，持有数据库凭据和连接 |
| `remote-approval` | 配对二维码、手机通信、私网和中继、通知登记与转发、签名回传、撤销 |
| `janus-app-notifications` | 独立部署的 Relay、Push Gateway 和 APNs 服务 |

插件管理协议为 1。手机的请求格式、Relay 协议和推送路由不变。Ubuntu 通过 `/run/janus-approval/dispatch.sock` 传递一次性公开申请和签名，连接断开会结束相应授权。原 Agent 继续通过 `janus session serve --remote-approval` 访问 Core。Mac 保留 local、remote、either、both 和 quorum，必须由手机批准的策略在手机服务不可用时无法通过。either 仍允许本机批准。

## 查看与维护

原插件名 `mobile` 和 `approval` 仍可用于旧脚本。命令输出与补全使用新名称。服务名、安装目录和签名标识保持不变。`janus approval` 仍用于授权管理。

```sh
janus plugin list
janus plugin info remote-approval
janus approval transport show
```

Ubuntu 的通道查看、配对与插件变更使用 sudo。macOS 插件变更和配对使用登录用户。两端修改通道均需 sudo。专用 Mac 安装可将命令中的 janus 替换为 `"$HOME/Library/Application Support/JanusApproval/janus"`。

日常升级使用 `janus upgrade`。Ubuntu 用普通用户的网络环境完成下载和验签，在安装阶段请求管理员授权。这会同时检查 Core 和已安装插件。直接通过包管理器更新 Core 后也可执行同一命令补齐插件。以下命令用于首次安装和单独维护。下载使用与当前 Core 版本一致的官方稳定版的资产名和 SHA-256，检查平台、版本及握手。Mac 同时核对 Developer ID、团队、程序标识和公证。

```sh
janus plugin install remote-approval
janus plugin upgrade remote-approval
janus plugin rollback remote-approval
janus plugin remove remote-approval
```

升级、回退和卸载要求服务空闲。回退仅支持已有上一份可验证的插件版本。旧版单体服务使用迁移备份恢复。移除前 Mac 须检查并处理仍依赖手机的设备策略，Ubuntu 须先停用会话服务和 socket。卸载保留配对和通道设置。

## 已部署主机迁移

1. 在开发 Mac 执行 `make package-approval`，使用已配置的 Developer ID。生成 `build/approval-plugin/mac` 和 `build/approval-plugin/ubuntu`，可用 `LINUX_ARCH=arm64` 指定 Ubuntu 架构。将目标目录及校验清单通过可信渠道送到对应主机并独立核对来源。安装包不携带主机凭据。离线模式使用对应 Core 内置的插件摘要，不能用环境变量或任意校验文件替代。
2. 在目标包目录执行 `bash install.sh --check`。确认没有待审批、配对或活动会话。Mac 使用 `bash install.sh --install`，Ubuntu 使用 `sudo /bin/bash install.sh --install`。升级脚本仅适用于原有服务首次迁移，后续使用统一升级命令。
3. Ubuntu 迁移前须确认旧配置的 Phone 或受管理员保护的独立公钥与现有主手机一致。脚本兼容共用此手机的 Relay 管理员公钥。它会把原 devices.json 复制到 Core 的独立目录，核对原件，保留原服务目录。部署前检查自定义 systemd drop-in，数据库专用限制应应用于 Core。脚本会复制已有的 10-acceptance.conf。
4. 核对 `plugin info remote-approval` 和 `approval transport show`，Mac 再核对 `approval show DEVICE_ID`。验证手机原记录、通知只到达一次、签名决定和撤销。不要在回归中读取业务数据。
5. 迁移启动失败时脚本尝试恢复旧程序和服务。Mac 备份在 JanusApproval 下的 plugin-backup.* 及旧程序旁的 .legacy，Ubuntu 在 /var/backups/janus-approval.*。恢复时先停止对应服务，核对备份和单元文件，避免把旧 Ubuntu 服务装入拆分后的新单元。

## 构建与发布

稳定版统一从上级 Homebrew 目录运行共享发布器。Core 和所有插件使用同一份 `VERSION.txt`。将示例中的 `janus-notary` 换成本机钥匙串里已有的公证配置名。在准备前可将本版说明写入 `release-notes/vX.Y.Z.md`，标题与标签始终为 `vX.Y.Z`。

```sh
./publish.sh --target homebrew-janus --dry-run
PUBLISH_NOTARY_PROFILE="janus-notary" ./publish.sh --target homebrew-janus --prepare --bottle
# 审核并提交源码和生成的 Formula 后再发布
./publish.sh --target homebrew-janus --apply --bottle
```

`scripts/native-assets.json` 列出 8 个附加发行文件和 4 个待公证的 macOS 插件。共享发布器调用 `make package-native-assets` 打包，在 Apple 接受公证后调用 `make verify-native-assets` 验证移动插件和 Ubuntu 安装包。使用独立 Tap 的版本包含 3 份 macOS Core 归档、2 份移动插件包、4 个审批插件、2 份 Ubuntu 包、2 个 Bottle、`SHA256SUMS` 和独立签名 `SHA256SUMS.sig`。变更产物时同步更新清单与打包目标，无需复制发布脚本。

启用 `signed_manifest` 后，发布器通过 `scripts/sign-release.swift` 使用与代码签名相同的 Developer ID 身份对产品标识、仓库地址、版本和校验清单签名，再用 `internal/upgrade/publisher.pem` 验签。正式发布前再次验签并回读全部上传资产。更换签名密钥前，须先用旧密钥发布能同时识别新旧公钥的过渡版，确保已安装的客户端可以升级。

首次安装使用 `brew install leo1394/tap/janus`。Janus 发布器仅向源码仓库发布签名包、校验清单和升级兼容包，无需 Tap 写权限。`legacy_upgrade_bottles` 为已安装的 CLI 保留两种本地安装归属。标准文件名使用单连字符，旧 Tap 的兼容包使用双连字符。源码仓库保留兼容配方。

[独立 Tap 工作流](https://github.com/leo1394/homebrew-tap/actions/workflows/update.yml) 每 15 分钟检查公开的稳定版，核验通用安装包和公证签名，测试后自行构建 Bottle 并生成配方。如果分发失败，在 Tap 工作流中选择 `janus` 重试。无需重新发布 Janus。

`make package-approval-assets` 构建 darwin、linux 的 arm64 和 x86_64 独立可执行文件。发布前对 Mac 资产完成公证，并将对应平台的 `janus-approval_VERSION_OS_ARCH` 随稳定版发布。没有发布时使用配套离线包的 `janus plugin install remote-approval --file /absolute/path/to/janus-approval`。常规 macOS Core 包不含审批插件。Ubuntu 的 janus_VERSION_linux_ARCH.tar.gz 提供主机端 CLI、Core 服务、配套插件和 systemd 单元。升级已拆分的服务时保留现有配置，install.sh 仅用于从旧单体服务迁移。

新装 Mac 默认准备 Gateway 节点，按 `approval transport show` 提示用 sudo 设置 Relay origin，再用管理员手机扫码。私网主机需先配置本机证书、监听地址和受信手机网络。Ubuntu 首装须由管理员按 [Ubuntu 部署说明](README.md) 预置服务账号、单元和凭据。
