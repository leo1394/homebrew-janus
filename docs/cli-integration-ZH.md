[English](cli-integration.md) | [简体中文](cli-integration-ZH.md)

# Agent CLI 接入 Janus

Janus 负责原生授权、钥匙串访问和 IAM 登录。已接入的 CLI 通过受限会话检查身份，密码和令牌留在 Janus。请先确认 IAM 服务支持下文的登录协议。

## 1. 登记账户

```sh
janus credential --add iam --iam-host iam.example.com --environment test --username USER --json
```

用户只在 Janus 原生窗口输入密码。成功响应的 `resourceID` 是后续会话入口；也可以从 `janus credential --json` 读取账户 `id`。ID 是不透明标识，当前格式为 `janusacc-xxxx-xxxx-xxxx-xxxxxxxxxxxx`，不要自行生成或从用户名推导。已有 CLI 应重新发现当前 ID，不要缓存旧 ID 格式。

把 `iam.example.com` 换成 IAM 主机名，不能包含协议、端口或路径。Janus 只使用 HTTPS 443，拒绝重定向。原生授权绑定主机、请求头命名空间、环境和用户名。会话请求只接受已登记的资源 ID，不接受目标地址。

适配器使用 `POST /api/v1/auth/login`、`GET /api/v1/auth/me` 和 `POST /api/v1/auth/logout`。服务应返回 HTTP 200 和包含 `code: 0` 的 JSON，登录和身份结果放在 `data` 中。默认请求头为 `X-IAM-Environment`、`X-IAM-User-ID` 和 `X-IAM-Tenant-ID`。如服务使用其他前缀，登记时可用 `--iam-namespace example` 指定中间字段。其他认证协议需要独立适配器。

旧版未绑定主机的凭据不能直接沿用。如果返回 `credential_rotation_required`，请核对已登记的主机，再用 `janus credential --rotate ACCOUNT_ID` 在原生窗口重新验证。验证成功后保留原账户 ID 和旧钥匙串条目。不要把密码写入对话、命令行、环境变量、日志或配置。

## 2. CLI 启动授权进程

使用进程 API 启动可信安装路径下的 Janus，不拼接 shell 命令：

```text
janus session serve --idle-timeout 15m
```

保持该子进程及 stdin/stdout 管道存活。stdin/stdout 使用 UTF-8、每行一个 JSON 对象；stdout 仅用于协议，stderr 与业务结果分开处理。按顺序发送请求并等待同一 `requestID` 的响应。输入单帧上限约 64 KiB，不发送密码、token 或额外参数。

这不是 A2X，也不是 JSON-RPC 2.0；字段大小写必须与下列示例一致。`janus bridge` 面向远端 Agent 桌面会话，不是 CLI 账户授权入口。

## 3. 申请、使用与关闭

申请授权：

```json
{"version":1,"requestID":"1","method":"session.request","parameters":{"resourceID":"ACCOUNT_ID"}}
```

Janus 弹出原生系统验证，成功后返回：

```json
{"version":1,"requestID":"1","response":{"sessionID":"SESSION_ID","state":"active"}}
```

在同一管道请求身份信息：

```json
{"version":1,"requestID":"2","method":"session.execute","parameters":{"sessionID":"SESSION_ID","operation":"inspect","subset":"identity"}}
```

结果位于 `response.result`，包含 `authenticated`、`environment`、`system` 和经过筛选的 `principal`（`id`、`tenantID`、`username`、`displayName`），不包含 token。

列出当前管道的会话：

```json
{"version":1,"requestID":"3","method":"session.list","parameters":{}}
```

显式退出：

```json
{"version":1,"requestID":"4","method":"session.revoke","parameters":{"sessionID":"SESSION_ID"}}
```

成功返回 `response.revoked=true`，随后进程退出。CLI 应等待响应再关闭管道；不要用一次性管道批量写入后立即 EOF，EOF 会取消授权。每个进程只承载一次账户授权，不能用另一个进程或复制 session ID 复用它。

用户也可执行 `janus session list`、`janus session close SESSION_ID` 或 `janus session revoke SESSION_ID` 管理会话。

## 4. 生命周期与错误处理

- 闲置期限默认 15 分钟，允许 `5m`～`1h`；成功操作重置计时，列表或状态轮询不重置。
- EOF、显式撤销、账户删除/替换、闲置到期会结束授权。远端 token 到期需要重新授权，不自动刷新。
- 处理 `response.error`：`approval_denied`（原生授权未完成）、`resource_unavailable`（资源不可用）、`unsupported_operation`（操作或参数不支持）。登录或运行失败也可能直接导致 EOF/进程退出，不能只检查 JSON 错误。
- 用户取消时停止当前流程；到期后，在用户再次需要操作时重新启动授权，不能循环弹窗或静默绕过 Janus。
- 本地关闭确认不等于远端 logout 成功；远端 logout 为尽力执行。
- 会话 ID 不是 bearer token。同 UID 的完全权限进程不属于强隔离保证，不能把此机制描述为可阻止所有本机恶意进程。

## 5. 接入其他 CLI/provider

CLI IAM 分支只允许身份检查（MySQL 只读分支见第 6 节），不能透传任意 URL、HTTP header 或业务请求。新增 provider 时需要：

1. 在 `internal/store/accounts.go` 登记 provider 元数据及约束；接入方的名称和域名由部署方提供，不写入公共代码、文档或架构图。
2. 在 `internal/cliprovider/` 实现登录、身份校验、token 生命周期和退出；token 留在 Janus，响应仅返回允许字段。
3. 在 `pkg/cli/credentials.go` 和原生 helper 中接入账户登记、恢复及对应名称/图标；遵循现有签名、父进程校验和钥匙串策略。
4. 为 `session.execute` 明确逐项操作白名单、参数与结果结构；业务 API 必须显式实现，不能退化为“返回 token 给 CLI”。
5. 覆盖首次登记/取消、错误密码回滚、连接复用、撤销、EOF、闲置到期、成功操作重置计时及凭据删除后的失效测试。真实资源验收由用户在原生 UI 完成授权。

核心实现：`pkg/cli/mysql.go` 注册 `session serve`，`internal/cliprovider/session.go` 定义 stdio 协议，`internal/cliprovider/client.go` 实现当前 provider。


## 6. MySQL SQL 授权

MySQL 和 PostgreSQL 均按引擎、用户名、主机和端口登记实例。离线库清单见 `janus profile DEVICE_ID --json` 的 `instance.databases`。交互客户端的 `-d` 或 `USE` 只影响该会话，托管会话需要独立指定作用范围。

通过 `janus session serve` 的持久 stdin/stdout JSON-lines 连接使用 MySQL **设备 ID**。先通过 `janus connect DEVICE` 建立连接。只读 `session.request` 仅附着到当前连接，不重复弹窗或读取密码；写入/更改才申请按库原生授权。

### 当前连接默认覆盖所有可访问库的只读权限

省略 `scope`（或指定 `access: "read"`），直接复用当前连接的 `sql.query`、`sql.inspect`，响应包含 `readAccess: "all-accessible-databases"`。跨库读取无需重复授权，仍受 MySQL 账户权限约束。可选 `scope.database` 仅设置无库名前缀表的默认库，不限制读取范围。

```json
{"version":1,"requestID":"read-1","method":"session.request","parameters":{"resourceID":"MYSQL_DEVICE_ID","taskDescription":"查询指定任务"}}
{"version":1,"requestID":"read-2","method":"session.execute","parameters":{"sessionID":"SESSION_ID","operation":"sql.query","sql":"SELECT * FROM example.tasks WHERE parent_id = ? ORDER BY image_url","args":["PARENT_ID"],"maxRows":1000,"timeoutMs":60000}}
```

最初的 MySQL 连接窗口说明本机 Agent 可读取该账户有权访问的所有库表。不再要求账户自身只能拥有 SELECT 权限；Janus 通过 SQL 语法限制、服务端只读事务及 BASE TABLE 检查约束读取授权。`sql.inspect` 未指定默认库时列出账户可见的各库表元数据；指定默认库时列该库表，可用 `table` 查询列信息。

读取支持单表 SELECT、WHERE、GROUP BY、HAVING、ORDER BY、LIMIT，以及白名单聚合/标量函数；FROM 支持 `库.表`。值使用 `?`，标识符使用简单 ASCII 名称。JOIN、子查询、CTE、视图、过程、自定义函数、变量、锁定读、多语句、注释及引号标识符/字面量仍不支持。不会自动改写或重试。

### 写入和结构更改统一按库申请

新开一个 `session serve` 进程，申请 `scope: {"access":"write","database":"example"}`。一次原生授权覆盖该库支持的 INSERT、UPDATE、DELETE、ALTER，仍可读取，无需按语句类型重复申请。读取不能自动升级；写入必须指定库。旧的显式写操作列表也归一化为这两档权限，原生窗口完整提示写入和结构变更范围。授权不会提高账户自身权限。

```json
{"version":1,"requestID":"write-1","method":"session.request","parameters":{"resourceID":"MYSQL_DEVICE_ID","scope":{"access":"write","database":"example"},"taskDescription":"修改已确认任务的状态"}}
{"version":1,"requestID":"write-2","method":"session.execute","parameters":{"sessionID":"SESSION_ID","operation":"sql.update","sql":"UPDATE tasks SET status = ? WHERE id = ?","args":["done","TASK_ID"],"timeoutMs":10000}}
```

支持 `sql.insert`、`sql.update`、`sql.delete`：单行 `INSERT INTO 表 (列...) VALUES (?,...)`、`UPDATE 表 SET 列=?,... WHERE 条件`、`DELETE FROM 表 WHERE 条件`。只允许授权库内不带库名前缀的 InnoDB 基础表；UPDATE/DELETE 必须有 WHERE。多语句、跨库目标、过程和批量 INSERT 暂不支持。数据库管理员和表定义属于信任边界，触发器及约束可能产生服务端定义的关联影响。

成功写入只提交一次，返回 `affectedRows`；失败回滚，不自动重试。提交失败或无法确认回滚返回 `write_outcome_unknown_do_not_retry`。提交后断连也须先核对结果，不能直接重试。撤销授权不能撤回已经提交的修改。

### 表结构变更

直接使用已经获批的写会话 `SESSION_ID`，**不再申请 ALTER 独立授权**。写授权窗口同时提示 DDL 隐式提交和无法保证回滚。

```json
{"version":1,"requestID":"ddl-1","method":"session.execute","parameters":{"sessionID":"SESSION_ID","operation":"sql.alter","sql":"ALTER TABLE tasks ADD COLUMN note VARCHAR(100) NULL","timeoutMs":60000}}
```

本轮支持单次 ADD/MODIFY/DROP/RENAME COLUMN 或 ADD [UNIQUE]/DROP INDEX；仅作用于授权库内无库名前缀的基础表。支持常用数值、文本、日期类型；暂不支持默认值、生成表达式、外键、引擎修改、表迁移及多动作 ALTER。CREATE/DROP TABLE、TRUNCATE 等其他 DDL 尚未开放。DDL 不套用事务回滚保证；失败返回 `ddl_outcome_unknown_do_not_retry`，需要核对结构状态后再决定是否手动重试。取消不能保证回滚。

### 生命周期与限制

输入帧约 64 KiB、SQL 32 KiB；读取上限 1000 行、1 MiB、1024 列；超时默认 10 秒、最多 60 秒。结果超限或中断不返回伪完整结果。错误使用固定代码，不暴露服务端原始诊断。

同连接 `session.revoke` 或 `janus session revoke ID` 可撤销；EOF、闲置到期、底层连接断开、设备/账户绑定变动结束继承权限。只读子会话不能调用不受限的交互 query 接口，也不能借用其他连接的会话 ID；状态查询不延长闲置期。关闭子会话不关闭底层 owner 或其他交互会话。在途允许撤销，不允许并发执行；成功操作刷新闲置计时。ID 本身不授予权限。无当前连接时返回 `mysql_connection_required` 及 connect 建议，不自动认证。旧 owner 返回 `mysql_owner_upgrade_required` 及重连建议，不静默替换运行中的连接。自动测试与真实授权/数据库验收分别记录。

## 7. PostgreSQL

先用 `janus connect DEVICE_ID -d app` 连接设备上的目标库。在同一条 `janus session serve` 管道申请会话，后续请求使用返回的 sessionID。响应中的 `adapter` 为 `postgresql`，`readAccess` 为 `current-database`。同一设备的多个库共享设备 ID。`scope.database` 必须匹配已连接的库，仅有一个库在线时可以省略。Schema 默认 `public`。没有活跃连接时返回 `postgresql_connection_required`，不会读取密码。

```jsonl
{"version":1,"requestID":"pg1","method":"session.request","parameters":{"resourceID":"DEVICE_ID","scope":{"access":"read","database":"app","schema":"public"}}}
{"version":1,"requestID":"pg2","method":"session.execute","parameters":{"sessionID":"SESSION_ID","operation":"sql.inspect","table":"orders"}}
{"version":1,"requestID":"pg3","method":"session.execute","parameters":{"sessionID":"SESSION_ID","operation":"sql.query","sql":"SELECT id FROM orders WHERE id = $1 LIMIT 1","args":[42]}}
{"version":1,"requestID":"pg4","method":"session.revoke","parameters":{"sessionID":"SESSION_ID"}}
```

`sql.inspect` 列出基础表或指定表的列。`sql.query` 支持 `SELECT 1`，或从单个使用内置类型的普通基础表选择指定列、`*` 或 `count(*)`。使用简单标识符，可选一个与 `$1` 比较的条件、单列 ORDER BY 和 LIMIT。服务重建 SQL，固定搜索路径并在只读事务执行。拒绝系统 Schema、越界引用、视图、任意函数、多语句、写入和 DDL。结果上限 1,000 行和 1 MiB，默认超时 10 秒，最长 60 秒。撤销、断开、凭据变更、关闭管道或闲置到期后授权失效。终端切库不会迁移授权。
