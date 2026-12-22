# Janus 手机审批 · 首期验证

本页介绍默认的 Tailscale 私网模式。需要手机免 VPN 时，可额外部署 Janus Approval Relay 验收版。两种通道共用原审批服务，只有中继提供公网接口。请勿把现有审批端口映射到公网。

功能需要显式启用。已在隔离环境完成 Ubuntu、真实 iPhone 和 MySQL 联合验证。普通 session serve 和 macOS 钥匙串路径保持不变。

## 边界

每个服务实例仅允许一个 Linux UID、一台手机、一条 MySQL 设备记录和一个库，同时最多一项申请或授权。客户端通过 Unix socket 与服务通信，服务用 SO_PEERCRED 核实 UID。同一 UID 下的进程共享身份，请为 Agent 分配独立账号。手机看到的身份是该 UID。被批准的 Agent 可读取结果，不得向其提供服务目录、数据库密码、系统管理权限或服务账号访问权。

私网模式下，手机通过 Tailscale 查询申请。可选的 APNs 系统通知默认显示手机本地解密的概要，隐私模式或旧版本显示通用提醒，点开后仍需连接私网并验证身份。Listen 必须为 Ubuntu tailscale0 网卡上的地址，示例地址请替换为 tailscale ip -4 的实际结果。主机防火墙只放行 tailscale0 入站，tailnet 访问策略只允许审批设备访问配置端口。TLS 1.3、系统证书验证和叶证书 SHA-256 固定共同认证主机。主机以管理员预登记或扫码登记的 P-256 公钥验证手机。切勿暴露到公网。授权不解锁任何 macOS 用户钥匙串。

## 手机局域网验证

Mac 作为第二台授权主机时使用 [Mac 双主机通知验收](macos/README.md)。用户级服务支持配对、真实 APNs 推送和签名决定，申请使用合成目标，不开放 Mac 数据库或钥匙串会话。

真机调试使用独立的合成服务和 Mac 局域网 IP，详见 Janus Approval。该服务不接入凭据和数据库。

## 准备测试环境

1. 按 [远程授权插件](PLUGIN.md) 构建离线包或使用已发布的匹配版本。已有单体服务走迁移流程，以下仅供全新部署。
2. 在 Xcode 打开 Janus Approval 工程，配置签名团队和应用 ID。覆盖安装时保留原团队和应用 ID。仅支持 iOS 17+、已录入生物识别且具备 Secure Enclave 的真机。App 首次运行生成硬件密钥，仅保存系统封装后的表示。配对时由 App 自动提交公钥。生物识别集合变更后，先停用旧绑定，再重新配置。
3. 部署机使用支持 LoadCredentialEncrypted 的 systemd。由可信管理员创建无登录服务用户及同名组 janus-approval、janus-approval-core，另建 janus-agents 组，仅加入专用 Agent 账号。先将核心服务安装到 /usr/local/libexec/janus-approval-core，将 janus 客户端放入 Agent 的 PATH。二进制、配置及单元文件由 root 管理，禁止 Agent 修改。
4. 管理员将 config.example.json 复制为 /etc/janus-approval/config.json，配置数字 UID、主机标识、私网监听地址、手机公钥（新部署保留空字符串，升级保留原 Phone 值）、数据库地址与端口、独立只读账号、库名及策略版本。数据库账号仅授予测试库所需的 SELECT，禁止写入、跨库和管理权限。MySQL 使用系统信任链和主机名校验，禁止降级。使用合成数据。
5. /etc/janus-approval/server.crt 存放手机信任且匹配域名的 PEM 证书链。服务从证书唯一的非通配 DNS 名和 Listen 端口生成邀请，并附上叶证书指纹。多域名或通配证书需在配置的 PairDomain 填入与证书匹配、手机可达的完整域名，不带端口。管理员通过安全凭据配置工具创建单元文件指定的两份加密 systemd 凭据，名称分别为 mysql（密码原始字节，不带附加换行）、tls-key（PEM 私钥）。不要在命令行、环境变量、日志或聊天中传密码。systemd 在服务启动时提供运行时解密文件，程序仅在签名批准后读取数据库凭据。服务账号或 root 失陷仍可能暴露凭据。
6. 将 janus-approval.service、janus-approval-core.service 和 janus-approval.socket 安装至 /etc/systemd/system。运行 systemctl daemon-reload。提前创建 /var/lib/janus-approval（janus-approval 属主和组，0700）及其 transport.lock 空文件（同属主，0600）。配置与证书应允许 janus-approval 组读取，仅 root 可写。由管理员安装 `remote-approval` 插件并启动，先不启用会话 socket。仅向可信手机开放私网监听端口。
7. 配对后通过独立可信渠道核对原手机公钥，将核对过的 65 字节 P-256 原始公钥保存至 /etc/janus-approval/trusted-phone（root:root，0600）。不可自动接受插件上报的新信任锚。配置过 Phone 的主机须与其一致。确认后运行 `sudo systemctl enable --now janus-approval.socket` 并启动 janus-approval-core.service。设备 ID 记录在 Core 服务日志，注册表位于 /var/lib/janus-approval-core。修改数据库配置或凭据时递增 Revision 并重启 Core。丢机后先停用会话 socket、Core 和审批服务，再独立验证新手机身份并更换信任锚。

## 在手机上添加主机

每个独立的审批服务首次绑定一次。同一台手机可以管理多台主机，每台主机仍只信任一台手机。升级 CLI、重启服务或新建会话无需重新绑定。已配对的旧版 App 覆盖安装后会从本机记录恢复原主机。

1. 连接 Tailscale。在审批主机的私密管理员终端执行 `sudo /usr/local/bin/janus approval pair`。此命令与普通设备连接的 `janus pair` 分开。确保二维码和白色边缘完整显示。新版 App 可读取紧凑二维码及旧版邀请，建议先升级 App。
   - iTerm2 或 WezTerm 可执行 `sudo /usr/local/bin/janus approval pair --inline`，以 32 列宽的等比图片显示二维码。远程登录或 sudo 可能不传递终端类型，建议显式指定。若图片未显示，按 Ctrl+C 后使用 `--inline=false` 输出字符二维码。
2. 在 Janus Approval 首页点右下角「+」，选择「扫码添加」，允许相机并完成 Face ID。默认同时尝试登记通知。确认手机显示正确主机，终端显示配对成功。无需输入地址、指纹或公钥。
3. 无法使用相机时，先按 Ctrl+C 关闭旧邀请，运行 `sudo /usr/local/bin/janus approval pair --manual`，在「手动输入」粘贴完整的一次性配对串。每次只允许一个邀请，3 分钟后、成功登记或终端断开时失效。仅使用自己从可信主机生成的邀请，不要截图、转发或记录。
4. 首次扫码会将公钥保存在服务状态目录中的 `paired-phone`。已绑定主机只接受原手机密钥。相同地址再次扫码会更新原记录并保留备注。换证后用原手机重扫并核对通知状态。
5. 在手机左滑「移除」只删除本机记录。更换或遗失手机时，管理员应先停止审批 socket、Core 和插件服务，撤销旧手机的私网访问，清除旧 Phone 配置、对应的 `paired-phone`、概要密钥 `preview-<route>` 和推送登记文件，递增 Revision 后重新启动并登记。保留数据库注册表和凭据。

成功配对或通过签名验证查看申请后，服务通过 HTTPS 响应头 `X-Janus-Platform` 告知设备系统类型。Ubuntu 由本机 `/etc/os-release` 的 ID 识别。旧配对在首次查看设备时更新图标。系统类型只用于显示，不参与授权判断。

## 会话示例

启动长连接，保持 stdin 打开。每次只发一行，收到结果再继续。调用方应允许至少 120 秒审批时间及额外数据库建连时间。

```sh
janus session serve --remote-approval
```

```json
{"version":1,"requestID":"r1","method":"session.request","parameters":{"resourceID":"database:<UUID>","scope":{"access":"read","database":"reports","operations":["sql.query","sql.inspect"]}}}
```

点开通知或手机清单中的设备后，App 自动验证身份并读取当前申请。核对主机、UID、设备、账号、数据库和时限后批准或拒绝。查看与批准分别需要一次生物验证。主机确认批准后仍需建立数据库连接，客户端以 active 响应为准。仅支持固定只读权限包，查询使用无库名前缀的表名。

```json
{"version":1,"requestID":"r2","method":"session.execute","parameters":{"sessionID":"<原连接返回的 ID>","operation":"sql.inspect"}}
{"version":1,"requestID":"r3","method":"session.revoke","parameters":{"sessionID":"<原连接返回的 ID>"}}
```

手机也可以刷新后撤销。连接结束、撤销、空闲 15 分钟或批准后 30 分钟到期均需要重新申请。无网络时无法即时撤销，断网不会自动终止既有授权，操作未确认时请重新查询。禁止用于需要持续在线确认的高风险环境。

## 验证

- go test -race ./internal/approval ./internal/sessionserve ./pkg/cli ./cmd/janus-approval
- iPhone 端请在 Janus Approval 项目中独立构建。
- 本地模拟使用一次性测试签名密钥和假数据库后端，覆盖重复批准、签名篡改、过期、拒绝、断线、只读操作、越权和撤销。模拟不能验证系统服务隔离、TLS 证书部署、Face ID 或真实数据库权限。
- 上线前还需独立安全审查、密钥轮换演练、网络失联策略和拒绝服务测试。APNs 需单独配置和真机验收。
