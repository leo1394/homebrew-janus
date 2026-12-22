# Mac 双主机通知验收

此服务在已登录的 Mac 用户会话运行，用于验证 iPhone 配对、APNs Sandbox 推送、查看申请和签名决定。它没有数据库后端。申请里的 `fixture.invalid` 和 `mac_demo` 是合成数据。即使误点批准，也只结束测试，不会获取数据库凭据或创建租约。正常的 Janus 会话仍按原流程审批。

全新 Mac 只使用公网中继时，可改用网关安装方式，该方式不依赖 Tailscale 和本机 APNs 密钥。

## 使用

服务安装在当前用户的私有目录。运行 `"$HOME/Library/Application Support/JanusApproval/JanusPair"` 可以打开扫码窗口，成功或过期时自动关闭。也可以在本机终端显示二维码，无需 sudo。

```sh
cd "$HOME/Library/Application Support/JanusApproval"
./janus approval pair --inline
```

用 iPhone 扫码并选择同时登记通知。iTerm2 或 WezTerm 支持 32 列图片。其余终端可用 `--inline=false`，需要手动输入时用 `--manual`。配对邀请限用一次，3 分钟后失效。已登记同一手机时无需重复操作。

```sh
"$HOME/Library/Application Support/JanusApproval/janus-approval" test
```

保持终端开启。点开系统通知，核对主机及测试库，选择拒绝。比对 `agent.log` 里同一申请的 requested 和 deny。再从 Ubuntu 发起一笔通知测试，确认无需切换设备即可打开 Ubuntu 的申请。APNs 接受只说明推送已提交，送达及跳转应以手机显示为准。

## 安装

1. 需要 Go、Xcode 命令行工具、Tailscale、Janus 开发版 App 和 Janus Sandbox 专用 APNs 密钥。当前提供方固定为开发团队 9DL29GTL2M 和主题 com.janus.ai.approval.dev。配置时只允许预期的 iPhone 从其 Tailscale IPv4 访问 Mac 的 28443 端口。不要使用公网监听或转发。
2. 在仓库根目录构建，使用当前用户独占的状态目录。签发 Tailscale 证书前确认可以把设备域名写入公开证书透明度日志。将以下变量设为实际设备名称、完整 Tailscale 证书域名、Mac 和手机的 Tailscale IPv4 地址。
   ```sh
   umask 077
   dir="$HOME/Library/Application Support/JanusApproval"
   mkdir -p "$dir" build/mac-approval
   go build -trimpath -o build/mac-approval/ ./cmd/janus-approval ./cmd/janus
   swiftc -O deploy/approval/macos/JanusSigner.swift -o "$dir/JanusSigner"
   swiftc -O deploy/approval/macos/JanusPair.swift -o "$dir/JanusPair"
   tailscale cert --cert-file="$dir/server.crt" --key-file="$dir/server.key" "$MAC_DOMAIN"
   "$dir/JanusSigner" setup
   python3 deploy/approval/macos/register.py --build build/mac-approval --host "$MAC_NAME" --domain "$MAC_DOMAIN" --local "$MAC_IP" --phone "$PHONE_IP"
   launchctl bootstrap "gui/$(id -u)" "$HOME/Library/LaunchAgents/com.janus.ai.approval.dev.agent.plist"
   ```
3. 在原生文件选择框选择 Janus 专用 .p8 并核对 Key ID。签名工具将密钥存入登录钥匙串，不把 .p8 复制到服务目录。更换签名工具可能触发新的钥匙串确认。本机同一用户的进程处于同一信任边界，服务仅适用于受信的单用户验收环境。

## 主机通道策略

使用登录账户的 `janus approval transport show` 查看实际模式。用 `sudo "$HOME/Library/Application Support/JanusApproval/janus" approval transport set private` 保存私网模式并重启原用户的 LaunchAgent。系统配置按登录 UID 隔离。需要 dual 或 relay 时先登记本机的中继节点。操作步骤及限制见主机通道管理。配置的写权限归 root，登录用户仍控制此验收版 LaunchAgent 和程序，不能将其当作防止同账户替换程序的安全边界。

## 运行维护

- `launchctl print "gui/$(id -u)/com.janus.ai.approval.dev.agent"` 查看状态。登录后自动启动，退出登录、睡眠或 Tailscale 离线时不可用。使用 `launchctl bootout "gui/$(id -u)/com.janus.ai.approval.dev.agent"` 停止当前登录会话的服务，重新启动使用上面的 bootstrap 命令。
- 配置和状态位于用户目录下的 `Library/Application Support/JanusApproval`。私钥、订阅、配对文件和二维码均不得分享。更换手机需先停用服务和旧手机的私网访问，撤销旧的配对及通知登记并清理对应的 `preview-<route>` 概要密钥，核对新手机 IP 后再重新绑定。
- 使用 `openssl x509 -in "$dir/server.crt" -noout -enddate` 查看证书到期日。文件证书需在到期前续签。更换证书后重启服务并用原手机重扫，更新固定指纹及推送登记。
