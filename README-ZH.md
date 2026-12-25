[English](README.md) | [简体中文](README-ZH.md)

<img src="assets/logo.png" alt="Janus Confidential CLI 标志" width="64">

# Janus Confidential CLI

通过原生身份验证，统一管理 SSH 主机、PostgreSQL、MySQL 数据库、远程 AI Agent 与已接入的 Agent CLI 账户。

- **设备列表不保存密码。** Janus 使用系统保护的凭据存储。
- **更安全地管理 Agent CLI 账户。** 由用户在 Janus 窗口或私密终端输入密码。密码保存在钥匙串中，Agent 通过授权会话访问服务。
- **macOS 主连接验证一次，后续会话复用。** 已有主连接时不重复读取密码。
- **停止复用，保留工作。** `disconnect` 不打断已建立的终端会话。
- **支持 A2X Agent。** 支持所有遵循 [A2X 协议规范](https://github.com/leo1394/A2X)的 Agent。

## macOS 环境要求

macOS 14+（Apple Silicon 或 Intel）、系统 OpenSSH，以及可用的登录钥匙串。本机身份验证需要能访问对应的系统界面。

## macOS 安装

### Homebrew（推荐）

通过 Homebrew 安装，无需本地编译。首次安装只需获取[轻量级 Tap](https://github.com/leo1394/homebrew-tap) 中的配方和预编译发布包。

```sh
brew install leo1394/tap/janus
janus version
```

已通过 `leo1394/janus/janus` 安装的用户继续运行 `janus upgrade` 即可。请保留原 Tap，无需卸载或重复安装。

Tap 每 15 分钟检查一次稳定版。新版通过[分发检查](https://github.com/leo1394/homebrew-tap/actions/workflows/update.yml)后即可通过 Homebrew 安装。

### 独立安装（无需 Homebrew）

与 Ubuntu 共用[安装脚本](https://raw.githubusercontent.com/leo1394/homebrew-janus/master/install.sh)，自动选择并校验当前架构的二进制包。

```sh
curl -fsSL https://raw.githubusercontent.com/leo1394/homebrew-janus/master/install.sh -o janus-install.sh &&
  bash janus-install.sh --prefix "$HOME/.local"
export PATH="$HOME/.local/bin:$PATH"
export MANPATH="$HOME/.local/share/man:${MANPATH:-}"
janus version
```

使用 `--version X.Y.Z` 指定版本。将上面的环境变量设置加入 Shell 启动文件，可在新终端中继续使用。

独立安装器会为 PATH 上检测到的 Agent 注册 Janus skill。通过 Homebrew 安装或后续新增 Agent 后，运行 `janus skill install`。安装器保留已有同名 skill；Janus 注册的入口会读取当前 CLI 的指南，升级后自动生效。

`janus skill install` 会扫描 PATH 中的 Pi、OpenCode、Codex、Claude Code、DeepSeek Harness、Antigravity CLI、Grok Build、Kimi Code、CodeBuddy、ZCode 和 Cursor Agent。多个 Agent 共用同一目录时只安装一份。

如需导出标准 skill 供本地安装，运行 `janus skill install --output ./skills`。该命令跳过 PATH 扫描，只生成 `./skills/janus-confidential/SKILL.md`。可通过托管工具导入 `janus-confidential` 目录。请确保 Agent 的运行环境能执行 `janus skill guide`。

## Ubuntu 快速开始

Ubuntu 24.04 Server 和 Desktop（amd64、arm64）使用相同的安装命令。安装器会在需要时请求管理员授权。

```sh
curl -fsSL https://raw.githubusercontent.com/leo1394/homebrew-janus/master/install.sh -o janus-install.sh &&
  bash janus-install.sh
janus version
```

已有经过校验的 Linux 安装包时，可直接在解压目录执行 `bash install.sh`。登记设备时将示例换成你的 SSH 账号和主机。

```sh
janus spawn developer@staging.example.com -p 22
janus devices
janus connect ID
```

安装和登记时按提示完成管理员认证。Server 选择手机审批，首次私网配对需在同一 Tailscale 网络启用 HTTPS，确认允许证书公开主机域名后用 Janus Approval 扫码。在提示的证书到期日前运行 `janus approval pair` 更新配对。Desktop 可以选择本机认证。核对主机指纹后，输入并确认 SSH 密码。每次连接单独授权。

使用 `janus approval set ID` 修改授权方式、`janus rotate ID` 更换密码、`janus remove ID` 删除设备及凭据、`janus upgrade` 升级。详见 [Ubuntu 使用与维护](deploy/ssh/README.md)。

## 在远程 Mac Runner 上登记设备

通过自己的交互式终端登录 Runner，使用运行 Janus 的 macOS 账户。

```sh
janus spawn --input tty builder@example.com -p 3233
janus rotate --input tty DEVICE_ID
janus spawn mysql analyst@db.example.com --input tty --no-client
janus spawn pg analyst@db.example.com --input tty --no-client
janus credential --add iam --iam-host iam.example.com --environment test --username USER --input tty
```

`spawn`、`connect`、`rotate` 和 `credential` 支持 `--input auto|gui|tty`。默认 `auto` 在本机桌面使用窗口，在远程 SSH 会话或无桌面环境使用交互终端。`gui` 指定窗口，`tty` 指定当前前台终端。窗口被取消或输入失败会结束本次操作。

Janus CLI 和原生助手默认显示英文。输入方式只决定在哪里输入。macOS 系统提供的认证提示和按钮仍可能跟随系统语言。

首次 SSH 连接请独立核对 SHA-256 指纹，输入 `yes` 确认。新密码在 180 秒内输入两次，全程不回显。按 Ctrl-C 取消。数据库出现证书或明文警告时，核实后可输入 `once` 或 `remember`，直接回车取消。请勿在录屏、共享、自动化或 Agent 终端中录入密码。Janus 不接受通过参数、环境变量或标准输入管道传入的新密码。

若 macOS 登录钥匙串已锁定，Janus 会在交互式登记、更新密码或连接 SSH、MySQL、PostgreSQL 时提示解锁。桌面使用系统解锁窗口。在终端确认后，Janus 先向 macOS 发出一次不带密码的解锁请求。若系统完成解锁，原命令会继续。只有系统仍需要密码时，才会提示输入一次 **Runner 账户的登录钥匙串密码**（不回显）。确认和解锁共用 60 秒。出现设备密码提示时再输入目标密码。取消、超时或解锁失败会停止本次操作。Janus 不读取缓存的管理员密码，不保存登录钥匙串密码。解锁状态由 macOS 管理。

设备密码输入失败时，`PASSWORD_MISMATCH` 表示两次输入不一致，`INPUT_TIMEOUT` 表示超时，`INPUT_CANCELLED` 表示已取消，`INVALID_INPUT` 表示输入包含不支持的字符或长度超限。

终端会显示 `yes`、`once`、`remember` 和 `[Y/n]` 的选择。解锁提示中回车默认确认，信任提示中直接回车取消。若 0.6.2 在远程 Mac 上返回 `KEYCHAIN_UNLOCK_FAILED`，可在同一私有交互终端运行 `security unlock-keychain "$HOME/Library/Keychains/login.keychain-db"`，只在系统提示时输入密码。解锁成功后重试原命令。

输入方式不改变已保存凭据的审批策略。若后续连接需要本机认证，仍须在 Mac 上操作。要远程审批，请提前为支持的设备配置手机审批。非交互环境若返回 `KEYCHAIN_LOCKED`，请在 Mac 上解锁后重试。网站凭据仍使用原生窗口。

## macOS 第一次连接

准备可达的 SSH 主机及支持密码登录的账户：

```sh
janus spawn builder@example.com -p 3233
# 独立核对主机指纹后确认并输入密码。
# 退出远端 Shell 后，主连接仍可复用。
janus devices
janus rename builder@example.com 'Build Server'
janus connect 'Build Server'
```

列表字段为 `ID NAME PLATFORM TYPE APPROVAL CONNECTED READY`。SSH 行显示
`PLATFORM=terminal`、`TYPE=ssh`，`terminal` 不是命令或别名。

网络设备的 `CONNECTED` 表示本地连接可复用。`READY` 独立检查远端协议响应。MySQL 需要返回有效的握手包，PostgreSQL 需要响应 SSLRequest，SSH 和 A2X 需要返回 SSH 协议标识。探测不登录、不读取密码、不执行 SQL，也不验证 Agent 实例是否可用。

每次列表查询对同一协议、主机和端口只探测一次，最多 8 路并发。单个目标在 1 秒内未返回有效响应时显示 `✘`。整批网络探测限时 1.5 秒，来不及完成的项目显示 `-`。成功显示 `✔︎`。JSON 对应 `false`、`null` 和 `true`。

### 插件版本

执行 `janus upgrade`，一次确认即可升级 Core 和已安装的插件。升级前请结束配对、审批和授权会话。Ubuntu 使用当前用户的网络环境下载并验证所有组件，完成后才在当前终端请求管理员授权。安装进程独立验证签名，无需再次访问 GitHub。`--yes` 只跳过升级确认，不能代替系统授权。

```sh
janus upgrade --check
janus upgrade --diagnose
janus upgrade --download-only --output update.janus
janus upgrade --offline update.janus
```

`--check` 仅查版本。`--diagnose` 检查代理配置状态、发布清单和下载地址，不显示代理地址或密码。`--download-only` 生成签名升级包，不安装或覆盖已有文件。离线包需匹配目标系统、架构、安装方式、Tap 和所需插件。建议在目标机器联网时提前下载，保留 Homebrew 索引和 macOS 公证缓存。0.6.1 及更早的客户端需要先通过原安装渠道升级到支持上述选项的版本，旧发布包不支持离线验签。

如果 Core 已升级但插件更新失败，重新执行同一条命令即可补齐。直接通过 Homebrew 更新 Core 后也可以这样同步插件。用 `janus plugin list` 核对版本。单独的插件命令仍可用于维护。

### 远程授权插件（macOS 和 Ubuntu）

使用 `janus plugin list` 或 `janus plugin info remote-approval` 检查服务。本机授权（`local`）由 Janus Core 内置。可选的 `remote-approval` 插件负责手机配对、通知和远程审批通信。设备策略、最终验签和连接仍由 Core 管理。首次安装、旧服务迁移和离线包使用方式见 [Approval 插件](deploy/approval/PLUGIN.md)。

### 按设备管理连接授权（macOS）

Relay、Push Gateway 和独立 APNs 服务由同级项目 `janus-app-notifications` 提供，支持 Docker Compose 和 systemd 部署。

手机审批默认通过 Tailscale 私网。启用自托管 Janus Approval Relay 验收版后，可用 `janus approval pair --transport relay --inline` 生成一次性二维码。iPhone 无需连接 Tailscale 即可扫码，原私网配对仍可使用。

使用同版签名 CLI 和原生助手。修改前请断开所选设备的可复用连接。执行 `janus approval set`，用空格多选设备、A 全选、回车确认，再选统一的授权方式。红色 `[-]` 项不可选，按提示先完成配置。手机门限至少需要两部不同的已配对手机。

桌面默认通过 macOS 系统窗口验证身份。通过 SSH 管理 Runner 时，在私有前台终端显式执行 `janus approval set --input tty`。核对整批设备、目标和授权方式后，按提示输入 **Runner 当前本地账户的 macOS 登录密码**。原生助手调用 Open Directory 核验一次，不保存密码。登录钥匙串若已锁定，按单独的解锁提示处理。钥匙串解锁不能代替身份验证。连接设备时原有的审批要求保持不变。

```sh
janus approval set --input tty
janus approval set DEVICE_A DEVICE_B --mode either --input tty
```

每次修改前检查全部目标。若某次写入失败，Janus 会尝试恢复本批已写入的策略。若提示恢复失败或命令中断，请用 `janus approval show ID` 逐台核对。多设备的 `--json` 返回数组。

新设备默认使用 `local`。切换到 `remote`、`either`、`both` 或 `quorum` 前，先运行 `janus approval transport show`。当前启用的通道至少要有一个通知地址。私网使用 `sudo janus approval transport set private --private-endpoint https://host.example:28443`，中继使用 `sudo janus approval transport set relay --relay-origin https://relay.example`。请替换为实际证书域名和端口或已注册的中继地址。改址后用原手机重新扫码配对。服务不可用或缺少地址时，原策略保持不变，仍可切回 `local`。

```sh
janus devices
janus approval show DEVICE_ID
janus approval show DEVICE_ID --json
janus approval set DEVICE_ID --mode either
janus approval policy DEVICE_ID --mode both
```

| 模式 | 新连接的批准要求 |
|---|---|
| `local` | 仅本机 |
| `remote` | 仅所选手机，失联不会降级为本机验证 |
| `either` | 本机和手机都可处理，先到的有效决定生效 |
| `both` | 本机与手机均须批准同一笔申请 |
| `quorum` | 至少两部不同手机达到指定门限，本机不计票 |

涉及手机的请求有效期为 120 秒。达到门限前任何有效拒绝都会终止请求。设备 ID 绑定策略，重命名后仍有效。新策略仅用于本机保存的 MySQL、PostgreSQL、SSH 和 A2X 连接。数据库写入、凭据管理、主机密钥信任和 Agent MFA 仍单独验证。移动插件设备不使用这套策略。旧版 CLI 不执行新策略，请统一使用新版。

先启动 Mac 审批服务并用 `janus approval pair --inline` 配对主手机。可为其他审批人分别指定其 Tailscale IPv4 地址，扫码后用 `approvers` 核对公钥指纹。以下地址为示例。

```sh
janus approval pair --phone-ip 100.64.0.22 --inline
janus approval approvers
janus approval set DEVICE_ID --mode quorum --threshold 2
```

`janus approval approvers` 依次显示手机角色（主手机 `Primary` 或其他配对手机 `Secondary`）、配对端点、公钥指纹和本机备注。`gateway` 表示通过网关配对。私网配对会显示手机的 Tailscale 地址。指纹通常显示审批公钥 SHA-256 的前 16 位。配对协议不提供手机名称或型号。可用以下命令添加或移除本机备注，将 `FINGERPRINT` 换成列表中的指纹。

```sh
janus approval approvers label FINGERPRINT "工作 iPhone"
janus approval approvers clear-label FINGERPRINT
```

备注只在当前 Mac 上显示，按完整公钥指纹保存。更换密钥后需要重新核对并命名。备注不能用于选择审批人。

可用 `--approvers FINGERPRINT_1,FINGERPRINT_2` 指定审批名单。默认单手机模式使用主手机，门限模式使用设置时全部已配对的不同手机公钥。每把公钥只计一票，最多 16 把。后续配对不会自动更改已有名单。请由管理员核实每部手机属于不同审批人。证书或公钥更换后需重新核对并设置相应策略。

## 架构

### 核心模块与可选插件

Janus Core 默认提供 SSH、A2X Agent、MySQL、PostgreSQL 和 CLI IAM 服务。需要连接 Android、iOS 设备或查看移动应用的 SQLite 数据库时，运行 `janus plugin install mobile-devices` 在 Mac 上安装移动设备管理插件。

![Janus Core 的设备、会话、凭据和插件管理模块，以及内置服务与可选的移动设备管理和远程授权插件](assets/architecture-modules-zh-CN.png)

[查看矢量图](assets/architecture-modules-zh-CN.svg) · [高清 PNG](assets/architecture-modules-zh-CN.png) · [Mermaid 源图](assets/architecture-modules-zh-CN.mmd)

### 连接与授权

Janus 在 macOS 上运行。从左侧的调用方出发，沿紫色箭头可以找到处理请求的 Go 命令和会话组件，沿青色箭头可以看到它访问的资源。底部金色虚线标出本机依赖，包括私有存储、Swift 原生助手和系统钥匙串。

![Janus 连接与授权架构。终端可访问 SSH 和移动 SQLite，个人会话与委派任务分别接入 Agenux，托管会话访问 MySQL 或 IAM，浏览器扩展在核验后填表。](assets/architecture-zh-CN.png)

[查看矢量图](assets/architecture-zh-CN.svg) · [高清 PNG](assets/architecture-zh-CN.png) · [Mermaid 源图](assets/architecture-zh-CN.mmd)

<details>
<summary>按调用路径查看实现与授权范围</summary>

[命令入口](cmd/janus/main.go) 通过 [pkg/cli.New](pkg/cli/root.go) 注册命令并组装运行时。下表按调用方实际走的路径列出代码。

| 调用路径 | 运行方式与权限 |
| --- | --- |
| [设备与画像](pkg/cli/profile.go) | [设备与账户登记](internal/store/)和[移动历史](internal/mobile/history.go)提供离线查询。`devices --mobile` 按手机 ID 关联 SQLite。手机的连接状态不代表数据库已开放。 |
| [SSH 终端](internal/ssh/runtime.go) | 复用 OpenSSH 主连接，普通交互会话将终端交给系统 SSH。`disconnect` 停止接收新会话，已有通道可继续。 |
| [个人 Agent 会话](pkg/cli/agent.go) | [SSH 子通道](internal/ssh/subsystem.go)通过 subsystem 或 stdio 接入 Agenux。[桌面桥接](pkg/cli/desktop_bridge.go)以逐行 JSON 传递事件。独占会话的[恢复凭据](pkg/cli/session_keychain.go)按设备、实例、主体和会话隔离。[本机 MCP 工具](internal/mcpshare/)需显式允许。 |
| [委派任务](pkg/cli/agent_service.go) | `janus agent service` 维持一条已认证连接，[分别监听](internal/agentservice/service.go)所有者与委派方套接字。`janus agent a2x` 将一份已有授权映射为[本机 A2A 接口](internal/a2ahttp/)。Agenux 校验授权和任务归属。授权 ID 与会话 ID 用途不同。 |
| [托管会话](internal/sessionserve/serve.go) | `session serve` 按资源分派到 [CLI 身份服务](internal/cliprovider/)或 [PostgreSQL 和 MySQL](internal/sessionserve/mysql.go)。读取复用已连接的数据库服务，仅 MySQL 支持写入，需要另行批准并限定数据库。授权随调用连接结束、超时或撤销而失效。 |
| [移动应用 SQLite](internal/mobilesqlite/session.go) | 按库选择 Flutter 调试桥、Android 执行器或一致性快照。默认只读，只有符合条件的 Android 原生连接可经额外审批写入。此路径不对 `session serve` 开放。 |
| [浏览器扩展](browser-extension/) | Chrome 或 Edge 通过 [Native Messaging](pkg/cli/browser.go) 启动[本机宿主](internal/website/host.go)，按站点和页面核验填表请求。扩展在页面内填写表单。 |

[Swift 助手](native/)通过 macOS 钥匙串管理账户密码和独占恢复凭据。设备配置和画像保存在本机私有目录。导出的委派授权文件包含凭据，在调用方指定的路径以 `0600` 权限单独创建。

</details>

## AI Agent 连接

远端需运行 Agenux 服务：

```sh
janus spawn agent user@example.com -p 7263
janus connect agent-device-name
janus connect agent-device-name --empty
# 使用系统 SSH 接入时：
janus spawn agent user@example.com -p 22 --agent-transport stdio
```

新建 Agent 设备默认使用 `subsystem`；需要 stdio 时显式指定 `--agent-transport stdio`。运行 `janus spawn agent TERMINAL_ID` 或 `janus spawn agent TERMINAL_NAME` 可指定已有 SSH 终端，省略目标则通过选择器选择；非 terminal 类型会报错。选中后复用账户、主机和端口；已登记的对应 Agent 直接走 connect 流程。已有设备沿用保存的连接方式。

`connect` 根据设备类型自动选择连接方式；`--empty` 新建 Agent 会话。
支持交互终端的实例可直接进入 Agent 界面，任务型实例通过本机连接服务调用。
Agent 设备显示为 `PLATFORM=a2x`，类型由远端服务确认。

可用 `janus agent session history DEVICE SESSION_ID | less` 分页查看支持 `session.history` 的 Pi 和 OpenCode 会话。用 `janus agent session rename DEVICE SESSION_ID "新标题"` 设置标题。

Agent 终端默认使用 `--mouse auto`。支持 viewport v1 时，可在独立画面中用滚轮、触控板或 Page Up / Page Down 浏览历史。滚到终端历史开头后，Janus 会继续加载服务端可提供的原生对话。轻量分隔线下方是终端画面。历史中的用户输入保留原文，助手回复支持标题、列表、粗体和代码块。设置 `NO_COLOR` 可关闭历史消息的配色。浏览时新输出不会移动阅读位置，按键和粘贴不会发送到远端。按 End 或向下滚到底部即可恢复实时输入。只读查看者无需接管会话即可翻页。

按 Ctrl+] 再按 m，依次切换 auto、local 和 agent。使用 `--mouse local` 可拖选文本并使用宿主终端的复制、粘贴快捷键（macOS 上为 ⌘C、⌘V）和右键菜单。使用 `--mouse agent` 可在实时画面中透传鼠标事件。三种视口模式都支持键盘翻页。实时控制时 Ctrl+C 仍发送给远端。

旧服务端或连接时超过 400 列或 160 行的窗口沿用原始终端流，默认允许本地选择。设置 `JANUS_DISABLE_VIEWPORT=1` 可强制使用原有行为。普通 SSH 不受影响。

在 Agent 会话列表中停止或删除会话时，输入 y 后按回车确认。直接回车或按 Esc 取消。

在 macOS 上，使用 `janus connect AGENT_ID --input tty` 可在私有前台终端完成 Agent 双因素验证。服务端要求验证时，6 位数字逐位回显，退格可修改，Ctrl-U 清空，回车提交，Ctrl-C 取消。结束时会擦除输入行上的数字，终端录制仍可能保留内容。Janus 不保存验证码。

默认 `auto` 在本机桌面使用弹窗，在交互式 SSH 终端使用命令行。可用 `--input gui` 指定弹窗。输入方式不改变已保存 SSH 凭据的审批要求。
默认不共享本机 MCP 工具，仅通过 `--share-mcp` 显式允许的工具可用。
机器调用可使用 `janus agent info|status|send`，结果以 JSON 输出。
具体能力取决于远端 Agent 服务。

## 命令

<table>
<tr><th width="320">命令</th><th>用途</th></tr>
<tr><td><code>devices&nbsp;[--list|--json]&nbsp;[--mobile]</code></td><td>默认列出 SSH、PostgreSQL、MySQL 和 Agent 设备。加上 <code>--mobile</code> 才会同时显示 Android、iOS 和已登记的 SQLite 设备。</td></tr>
<tr><td><code>spawn&nbsp;USER@HOST&nbsp;[-p&nbsp;PORT]</code></td><td>SSH 认证成功且主连接就绪后才登记新设备。已有设备重连失败时保留原记录。</td></tr>
<tr><td><code>spawn&nbsp;pg&nbsp;USER@HOST</code></td><td>登记 PostgreSQL 设备并进入交互终端</td></tr>
<tr><td><code>spawn&nbsp;mysql&nbsp;USER@HOST</code></td><td>登记 MySQL 目标与账户，验证 TLS 后进入 SQL 会话</td></tr>
<tr><td><code>spawn&nbsp;agent&nbsp;USER@HOST</code></td><td>登记并连接远程 Agent</td></tr>
<tr><td><code>connect&nbsp;[ID|NAME]&nbsp;[--empty]</code></td><td>连接 SSH、PostgreSQL、MySQL 或 Agent；缺省进入设备选择器</td></tr>
<tr><td><code>disconnect&nbsp;[ID|NAME&nbsp;...]</code></td><td>停止主连接复用，保留活动 session；缺省进入选择器</td></tr>
<tr><td><code>bridge&nbsp;[ID|NAME]</code></td><td>通过逐行 JSON 为桌面客户端桥接已认证的 A2X/Pi 会话；缺省目标时列出 Agent 设备</td></tr>
<tr><td><code>remove&nbsp;[ID|NAME&nbsp;...]</code></td><td>缺省时多选设备或账户；拒绝同名歧义及删除被引用账户；删除 MySQL 设备保留账户，删除 PostgreSQL 设备需确认移除其凭据</td></tr>
<tr><td><code>credential&nbsp;--rotate&nbsp;ID|NAME</code></td><td>验证并切换 SSH、PostgreSQL、MySQL 或 IAM 凭据，保留旧条目</td></tr>
<tr><td><code>credential&nbsp;[--json]</code></td><td>列出账户；--edit 验证并更换密码，--remove 删除未被设备引用的账户</td></tr>
<tr><td><code>session&nbsp;list|close|revoke</code></td><td>查看或终止受管理的 PostgreSQL 和 MySQL 会话</td></tr>
<tr><td><code>rename&nbsp;ID|NAME&nbsp;NEW_NAME</code></td><td>修改设备显示名，忽略大小写判重。SQLite 文件名不变。含空格的旧名称需加引号，新名称可用多个单词。</td></tr>
<tr><td><code>help&nbsp;[command]</code>、<code>--help</code></td><td>无需初始化设备即可查看帮助</td></tr>
<tr><td><code>version</code>、<code>--version</code></td><td>显示版本号与编译日期</td></tr>
<tr><td><code>upgrade&nbsp;[--yes]</code></td><td>一起升级 Core 和已安装的插件</td></tr>
</table>

`upgrade` 不会在非交互环境静默批准更新，也不会隐式降级。对于 Homebrew 安装，Janus 从目标版本的 GitHub Release 下载 Bottle，校验 SHA-256、安装归属和可执行文件架构，再交给 Homebrew 安装。无需更新或克隆 Tap。缺少匹配的 Bottle 时停止升级。
独立安装校验发布包后统一更新 CLI、助手、手册和补全。手动安装的 `PREFIX/bin/janus` 可补建安装记录。源码构建需要重新构建。

## 使用说明

新增 Agent 时发现当前 SSH 用户可访问的实例：唯一实例直接连接，多个实例显示选择器。`--instance NAME` 指定固定路由，失败不回退。自动发现需要服务端部署相应支持；已保存设备继续使用其绑定实例。

- SSH 密码仅保存在 macOS 钥匙串，不写入配置或日志；当前支持密码登录。
- 凭据失效时，使用 `janus rotate ID|NAME`（等效于 `janus credential --rotate ID|NAME`）重新登记，验证成功后切换并保留旧条目。
- `disconnect` 和 `remove` 支持多个设备及多选器；单项失败不影响其他设备，活动终端会话保留。
- Agent 设备与恢复后的凭据记录需要 0.1.6 或更新版本。
- 安装包含 Shell 补全和 `man janus`；更多命令用法见 `janus help`。


## 数据库实例与会话

PostgreSQL 和 MySQL 都按引擎、用户名、主机和端口识别设备。主机名忽略大小写。每个设备关联一个账户、钥匙串凭据和一套 TLS 设置。换库不会新增设备，也不会修改其他会话。

```sh
janus connect DEVICE_ID -d orders
janus connect DEVICE_ID --database reports
janus session list
janus profile DEVICE_ID --refresh
janus profile DEVICE_ID -d orders --json
```

`profile` 默认离线显示已有观测。实例级 JSON 在 `instance.databases` 中列出各库的权限、范围和采集状态。只有显式刷新才查询连接状态。MySQL 的 Active 表示有会话选中该库，PostgreSQL 的 Active 表示有可复用的连接服务。未采集的权限为 UNKNOWN，不能据此推断只读。PostgreSQL 只刷新已连接库的详细权限，查看其他库可指定 `-d NAME --refresh`。MySQL 默认刷新实例与各库的授权摘要，加 `--show-all --refresh` 刷新表目录。

旧版本的同一登录记录在读取时归并，下一次写入登记文件时保存。配置一致时沿用最早登记的设备 ID 和名称，其他 ID 和名称仍可用于连接与查询 Profile。凭据或 TLS 配置冲突时保留各条记录，按设备 ID 明确选择。重命名和删除请使用当前设备 ID。迁移后旧缓存若与实例不匹配，可用 `janus profile DEVICE_ID --refresh` 重新采集。

## PostgreSQL

```bash
janus spawn postgres analyst@db.example.com -d app --tls verify --ca ./ca.pem --no-client
janus devices
janus rename DEVICE_ID pg_test
janus connect pg_test -d app
janus profile pg_test --refresh
janus profile pg_test --database app --schema public --table orders --refresh
janus profile pg_test --json
janus disconnect pg_test
```

`spawn postgresql` 支持别名 `postgres` 和 `pg`。默认端口 5432，`-d` 与 `--database` 等价。`spawn` 省略库名时先连接与用户名同名的数据库，仅当服务端返回该库不存在（SQLSTATE `3D000`）时，再尝试一次 `postgres`。显式指定库名、认证失败、权限不足或网络错误时均不换库。认证成功后才登记设备。

每次成功执行 `spawn`、`connect` 或 `\c` 切库时，Janus 都会重新查询允许连接且当前用户拥有 CONNECT 权限的数据库，并更新 Profile。指定 `-d`、使用 `--no-client` 或复用连接也会刷新。

`janus connect DEVICE_ID` 先实时查库。只有一个库时直接进入，有多个库时按 `/` 搜索并选择。非交互模式下有多个库时需要指定 `-d NAME`。查询失败时不会根据旧清单自动选库。`janus profile DEVICE_ID` 可离线查看上次清单和采集时间，加 `--refresh` 可立即更新。

PostgreSQL 按用户名、主机和端口识别设备，默认名称为 `analyst@db.example.com:5432`。`spawn` 和 `connect` 的 `-d` 只选择本次连接的库。切换库或重命名仍复用设备 ID、钥匙串凭据和 TLS 设置。使用 `janus credential --rotate DEVICE_ID` 轮换凭据。删除最后一个引用该账户的 PostgreSQL 设备时，原生窗口会请求确认删除对应凭据。

`--tls verify` 或 `--ca` 要求严格校验证书。默认 `auto` 先校验，信任证书指纹或在服务端明确拒绝 TLS 后使用明文都需要单独确认。请独立核对指纹。`--tls disabled` 显式选择明文。

每次执行一条以 `;` 结尾的 SQL。`\?` 查看帮助，`\l` 列库，`\dn` 列 Schema，`\dt` 列表，`\dv` 列视图，`\d public.orders` 查看列，`\du` 列角色，`\x` 切换纵向显示，`\q` 退出。事务结束后可用 `\c 库名` 切换到该设备上有权访问的数据库，无需另行登记，失败保留原会话。最多显示 1,000 行或 1 MiB 数据。

`profile` 默认离线读取缓存。`--refresh` 采集服务端、TLS、角色、Schema、可见表、列权限和行级安全状态，不读取业务行。权限汇总仅覆盖已观测范围，事务只读状态与 Janus 授权分别判断。[PostgreSQL 托管会话](docs/cli-integration-ZH.md#7-postgresql) 仅支持读取。

## MySQL

```sh
janus spawn mysql reader@db.example.com -p 3306 -d analytics
janus connect DEVICE -d orders
janus credential --json
janus credential --rotate ACCOUNT
janus session list
janus session close SESSION_ID
```

MySQL 省略 `-d` 时不选择默认库。进入后可执行 `SHOW DATABASES;` 和 `USE orders;`，切库只改变当前会话。

密码保存在登录钥匙串中。新设备默认使用 `--tls auto`，先按系统信任验证证书和地址。

- 私有证书或地址不匹配时，请通过独立渠道与管理员核对 SHA-256 指纹。选择“仅本次信任”或“信任并记住”后，连接仍会加密。证书变更需重新确认，过期证书不能获准使用。
- 仅当服务器未声明支持 TLS 且没有固定指纹时，Janus 才会询问是否允许明文。明文可能暴露凭据和数据。取消或超时会终止连接。
- “仅本次”涵盖当前连接及其共享会话。“记住”在登录成功后保存到该设备。已保存的设备沿用原设置。对明文设备再次运行相同的 `spawn mysql` 命令并显式加上 `--tls auto` 可尝试升级为加密连接。
- 使用 `--tls verify` 或 `--ca /path/to/ca.pem` 强制严格校验。使用 IP 时，严格校验要求证书的主题备用名称（SAN）包含该 IP。指定 CA 无法修正地址不匹配。`--tls disabled` 显式选择明文。

每个 SQL 会话使用独立连接；以分号结束 SQL，以 `\q` 退出，结果输出为 JSON。
`disconnect` 保留已有事务，但禁止新会话；`session close/revoke` 终止指定 SQL 会话。
删除 MySQL 设备保留账户；账户不再被设备引用后，可用 `credential --remove ACCOUNT` 删除。
更换密码验证成功后撤销该账户原有 SQL 会话。Agent 可通过 `janus session serve` 访问已连接的 MySQL 设备。写入需单独批准并指定数据库。网站填表由浏览器扩展处理。

## Agent CLI 账户

使用兼容 Janus 登录接口的 CLI 身份与访问管理（IAM）系统。请把示例主机、环境和用户名换成实际值，并在输入密码前核对目标。

```sh
janus credential --add iam --iam-host iam.example.com --environment test --username USER --json
```

将返回的 `resourceID` 交给已接入 Janus 的 CLI。它通过 `janus session serve` 请求原生授权、检查身份和撤销会话。密码保存在钥匙串，令牌由 Janus 持有。业务 API 需要单独接入。

从 0.2.11 或更早版本升级后，如果旧账户返回 `credential_rotation_required`，请先运行 `janus credential` 核对主机，再执行 `janus credential --rotate ACCOUNT_ID`，重新验证。账户 ID 保持不变。

接入方式见 [Agent CLI 对接规范](docs/cli-integration-ZH.md)。

## 网站账户

网站密码在 Janus 原生窗口录入，通过 Chrome/Edge 插件授权填写，不进入 AI 对话。填写不会自动提交，也不代表登录已经成功。

```sh
janus browser export ./janus-browser-extension
# 在浏览器加载该目录中的未打包扩展，然后复制扩展 ID。
janus browser install --browser chrome --extension-id EXTENSION_ID
janus credential --add website --domain example.com --username alice
janus credential --connect ACCOUNT_ID
```

首期支持普通 HTTPS 登录表单。恢复时先保存候选密码，实际测试并主动确认登录后才切换。`janus session close|revoke` 结束 Janus 授权，不清除网站 Cookie。见[浏览器接入说明](browser-extension/README-ZH.md)；商店分发及真实网站验收尚未完成。

## 设备画像

`janus profile [ID|NAME]` 查看缓存画像，不发起连接；`--refresh` 通过授权连接刷新，`--json` 输出结构化数据。
`janus devices --mobile` 和 `janus profile MOBILE_ID --refresh` 会更新手机的系统版本、构建号、生产商（`Make`）和设备型号（`Model`）。已授权的 Android 手机还会报告 API 级别、安全补丁日期和 CPU 架构。离线查询使用最近一次获取的信息，配对的 iPhone 可使用 Xcode 保存的版本信息。
`janus profile --mobile` 只列出已登记的 Android、iOS 和 SQLite 画像。也可直接用 Janus 设备 ID、唯一名称、iOS UDID 或已记录的 Android 序列号查询。iOS 画像单独列出 UDID（JSON 字段 `udid`）。手机画像默认读取本机历史，当前连接状态需用 `--refresh` 获取。SQLite 画像包含所属手机、应用和缓存表结构。
连接后采集 SSH 系统与资源、A2X 声明的 Agent 能力及 MySQL 可见数据库、各库表与视图目录和注释。
MySQL 字段与索引详情按需使用 `--database NAME [--table NAME] --refresh` 获取，不读取业务行或凭据。
Agent 未返回的模型信息保持未知。

MySQL 画像按账户、库或表汇总 `SELECT`、`INSERT`、`UPDATE`、`DELETE` 授权。`MySQL data access` 显示 `READ-ONLY`（只读）、`READ-WRITE`（读写）、`WRITE-ONLY`（仅写）、`NONE`（未发现上述授权）或 `UNKNOWN`（无法判定）。`limited scope` 表示权限仅覆盖部分对象，具体以列出的操作和对应库表为准。结构变更权限与服务器只读状态单独显示，Agent 写入仍需按库授权。

`janus profile DEVICE_ID --refresh` 刷新账户总览。加 `--database app --table orders` 可单独刷新某张表。`--json` 在各节的 `data.access` 提供摘要。Janus 不试写数据，也不保存原始授权语句。

## 开发

源码构建需要 Go 1.26+（或当前 macOS 要求的更新版本）与带 Swift 的 Xcode Command Line Tools。

```sh
go test ./...
make build
./build/bin/janus --help
```

本地构建可通过 `./install.sh --local build --prefix "$HOME/.local"` 安装。
目前已在 Apple Silicon 上验证；Intel 和其他支持的 macOS 版本尚未完成实机验收。

## 协议

项目采用 Apache License 2.0，见 [LICENSE](LICENSE)。第三方代码保留原有许可声明。

账户 ID 使用 `janusacc-xxxx-xxxx-xxxx-xxxxxxxxxxxx`，总长 36 字符，后缀为随机十六进制字符；设备与账户 ID 联合检查唯一性。旧账户 ID 仍可用于查找，原钥匙串映射保持不变。未被设备引用的账户可通过 `janus remove ACCOUNT_ID` 或 `janus credential --remove ACCOUNT_ID` 删除。

## 移动设备

`mobile-devices` 安装在 Mac 上，用于管理 Android、iOS 设备和移动应用的 SQLite 数据库。Homebrew 和独立安装默认只安装主程序及原生助手。升级保留设备历史、SQLite 登记和设备 ID。首次使用移动功能可在交互终端确认下载，或手动安装。

```sh
janus plugin list
janus plugin install mobile-devices
janus plugin info mobile-devices
janus upgrade
janus plugin rollback mobile-devices
janus plugin remove mobile-devices
```

插件按 macOS 架构下载。安装时验证 SHA-256、开发者签名、公证和协议。卸载保留设备记录，旧会话可继续使用已加载的版本。普通 `devices`、帮助和补全不启动插件。脚本、Agent 和 JSON 模式缺少插件时返回 `MOBILE_PLUGIN_REQUIRED`。自动化调用可设置 `JANUS_NONINTERACTIVE=1` 禁止自动询问安装。插件不会通过 SSH 代替移动连接。

插件下载和 `janus upgrade` 共用 macOS 的 `/usr/bin/curl`。遇到临时网络故障时最多尝试五次，重试间隔逐步延长并加入随机延迟，下载进度仅在终端的标准错误流显示。若服务器支持分段下载，重新执行命令可从断点继续。Janus 在线查询发布信息，重新校验 SHA-256 后才会复用缓存。每个组件和架构在 `~/Library/Caches/Janus/downloads/` 中保留一份已校验的安装包。

开发时用 `make package-mobile` 分别构建两个架构。`make package` 同时打包主程序和插件。开发构建保留调试信息，正式构建裁剪 Go 调试信息。使用 `-tags janus_no_plugins` 可关闭插件下载及执行。临时签名包仅供隔离测试，无法通过生产安装校验。

移动设备探测按需启用，依赖 ADB 或 Xcode CoreDevice。列表显示稳定UUID（输入仍兼容原始设备标识）；身份核对一致的USB和无线通道合并，可用USB优先。iOS 不提供设备 Shell，已授权的应用 SQLite 会话有独立入口。

```sh
janus devices --mobile
janus connect --mobile
janus connect DEVICE_SERIAL
janus pair DEVICE_SERIAL
janus pair --platform android --pair-address 192.0.2.10:37123 --address 192.0.2.10:40123
janus install --target ./app.apk --device DEVICE_SERIAL
```

`pair`探测已知端点后还会验证设备身份，ping成功不等于认证成功。配对码在ADB交互提示中输入。无线历史私有保存，按已知Wi-Fi环境匹配；无法读取Wi-Fi身份时不自动匹配历史。`install`复用PATH中的Ferrie，缺失时下载校验过的 Ferrie 0.2.8 到 Janus 私有缓存；应用安装及卸载重装确认仍保留，首版每次安装一台设备。

## 移动应用 SQLite

`janus devices --mobile` 按登记时保存的 `mobileId` 匹配手机。SQLite 的 `CONNECTED` 和 `READY` 与对应手机一致。找不到手机时两列显示 `-`（JSON 为 `null`）。这两列只反映手机状态，打开数据库时仍会检查应用权限。

从 Janus 0.2.12 起，运行 `janus spawn sqlite` 即可依次选择设备、应用与数据库。只有一个可选数据库时会自动选中。

```sh
janus spawn sqlite
janus spawn sqlite MOBILE_ID --app dev.janus.janussqlite --database inventory --mode auto --readonly
janus connect SQLITE_ID
janus profile SQLITE_ID --json
janus disconnect SQLITE_ID
janus remove SQLITE_ID
```

在 `Select application` 按 `/`，输入部分包名或 Bundle ID（例如 `/janus`）即可实时筛选，匹配时忽略大小写。用 ↑/↓ 移动，Enter 选择当前行，Backspace 修改关键词，Esc 清空搜索并恢复原列表。

默认的 `.mode table` 使用 MySQL 风格的带边框表格。结果超过终端宽度时，自动逐条记录纵向显示，每个字段单独一行。用 `SELECT * FROM plan LIMIT 5\G` 可以让单次查询纵向显示。用 `.mode vertical` 保持纵向显示，`.mode table` 恢复自动布局，`.mode json` 输出结构化数据。

用 `.columns plan` 对照字段、类型、默认值和主键序号，用 `.schema plan` 查看分行缩进的建表语句，用 `.indexes plan` 查看索引及其来源。`.mode json` 保留原始 SQL 和 PRAGMA 值。

`auto` 按库优先选择 [Flutter Debug Bridge](flutter/janus_sqlite_bridge/README.md)、Android arm64 调试执行器、一致性快照。临时部署和本机复制都需要确认。`live` 禁止复制，`snapshot` 仅导入获准的一致性副本。iPhone 需要开发容器权限及应用接入。输入 `.help` 查看命令列表，点命令无需分号。使用 `.tables`、`.schema products`、`SELECT * FROM products LIMIT 5;`、`.refresh` 和 `.quit`。只读会话不能修改数据，只有应用声明兼容的 Android 原生库才可通过 `.write` 申请本机原生授权。

重连重新核对实例。Profile 缓存结构，不保存业务行。断开会撤销会话，删除只清理本机登记。人工会话不向 Agent 开放 SQLite 执行权限。参见[技术设计及验收记录](docs/mobile-sqlite-design.md)。
