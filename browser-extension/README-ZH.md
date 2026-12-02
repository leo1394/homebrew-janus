# 网站账户与浏览器插件

先导出内嵌插件：

```sh
janus browser export ./janus-browser-extension
```

在 Chrome 或 Edge 扩展管理页启用开发者模式，加载该目录。复制实际扩展 ID，然后注册本机端：

```sh
janus browser install --browser chrome --extension-id EXTENSION_ID
janus credential --add website --domain example.com --username alice
janus credential --connect ACCOUNT_ID
```

Edge 使用 `--browser edge`。密码只在 Janus 原生窗口输入，不放入命令参数或聊天。打开 HTTP 或 HTTPS 登录页后点击插件，选择账户，通过系统身份验证后填写，再自行在网页提交。首期仅支持顶层、同源、POST 提交、一个可见密码框和可明确识别用户名框的普通表单；不支持多步骤 SSO 或跨域 iframe 自动填写。

`credential --edit/--rotate` 保存独立候选密码，不覆盖旧密码。在插件点击“测试候选密码”，自行提交并确认成功后，再点击“我已成功登录”，完成原生确认。此状态明确标为人工确认，不宣称自动验证。失败或取消时旧凭据仍被选用。

- 每次填写许可绑定 origin、窗口、标签页、文档，30 秒内有效且只能使用一次。
- 批准过程中导航会取消操作。已完成的填写回执可跨导航保留，供回到原网站后确认；它不能再次读取密码。
- `janus session list/close/revoke` 统一管理网站操作许可；撤销无法追回已填写的密码，也不会注销网站 Cookie。
- `browser install --idle-timeout` 接受 5m～1h，默认 15m。状态查询和重复回执不会延长授权。
- Native Messaging 校验扩展 ID；原生助手还校验启动本机端的 Chrome/Edge 签名。没有开放网页消息或公共 TCP 入口。
- 目标页面能读取已填写的密码；不能把插件当作受控浏览器或同 UID 恶意进程的完整隔离。
- `website/audit` 仅记录事件名和不透明 ID，不记录用户名、URL、密码或许可。每进程日志上限 8 MiB，满后需归档并重新连接。
- 删除账户清理当前凭据和当前候选项，之前恢复操作保留的旧项继续保留；钥匙串部分删除失败时保留账户以便重试。

卸载本机注册：`janus browser uninstall chrome`（或 `edge`）。账户和密码保留；现有授权会失效。插件可从浏览器自行移除。

本地开发验收请为所有命令设置 `JANUS_DEV_DATA_DIR="$HOME/.janus-website-accept"`，使用配套签名开发构建；注册器会在启动脚本中保留隔离目录。不要让旧稳定版读取含 website 账户的新设备库。当前扩展尚未发布到商店，浏览器实机、原生授权及真实网站登录需单独验收。

账户按严格协议、域名与用户名管理，并保留显式端口边界，不共享子域名，也不识别 SSO 对应的业务系统。`--url` 保存 HTTP(S) 登录地址及路径（例如 `/backend`），丢弃 query 和 fragment。`--connect` 打开保存的登录地址。`--domain` 仍默认 HTTPS 根地址。HTTP 在插件和原生授权窗口明确标记未加密，不复用 HTTPS 账户或许可。
