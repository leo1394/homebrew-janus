# Janus 移动应用 SQLite 交互访问技术设计

**设计稿 v1.0 · 2026-12-15 · 面向 Janus CLI、Flutter SDK 与移动端开发团队**

Janus 0.2.12 引入 `janus spawn sqlite`，按应用能力选择三种访问方式。本文中的命令、界面及协议包含设计示例，实际实现范围与真机验收记录见第 11 节。

## 1. 产品决策

开发者连接 Android 或 iPhone 后，执行 `janus spawn sqlite`，选择手机、应用、数据库，即可进入 SQL 终端。**默认只读，优先实时访问。** 用户无需预先了解数据库路径、手机端工具或应用使用的 SQLite 封装。

按具体数据库选择，依次考虑 **Flutter Bridge 实时访问 → Android 原生实时访问 → 一致性快照**。只在当前方式明确不具备所需能力时考虑下一项。首次把数据复制到电脑前须告知并获得同意。拒绝授权、身份不符、握手异常或连接中断时停止，不能切换通道绕过限制。

| 访问方式 | Android | iPhone 真机 | 是否需要应用改造 | 数据与写入语义 |
| --- | --- | --- | --- | --- |
| Flutter Bridge | 支持已接入且运行中的调试构建 | 同左，需可连接的调试服务 | 需要注册数据库 | 查询设备上的库。仅在应用提供安全写入能力且单独获批后写入 |
| Android Native | 需调试授权、可访问的应用沙箱和可用执行器 | 不适用 | 通常无需改业务代码 | 设备内独立 SQLite 连接。默认只读，写入需验证兼容性并单独授权 |
| Snapshot | 需有权获得一致的数据库副本 | 需应用提供导出，或开发工具允许导出容器 | 视导出途径而定 | 在 Mac 上只读查询某一时刻的副本，手动刷新，不回写 |

**适用边界**　支持经过授权的自有应用或测试应用。USB 连接、设备信任、开发者模式与应用私有数据访问是不同条件。不能承诺读取任意商店应用、任意加密库或所有厂商系统。设计不依赖 root、越狱、代码注入或绕过沙箱。首期只提供人工终端，后续 Agent 授权独立设计。

## 2. 命令与交互

### 2.1 入口和重连

```bash
# 缺省参数，依次选择手机、应用和库
janus spawn sqlite

# 指定手机，继续选择应用与库
janus spawn sqlite MOBILE_ID

# 指定完整目标，只允许实时读取
janus spawn sqlite MOBILE_ID --app com.example.inventory --database inventory.db --mode live --readonly

# 明确要求快照
janus spawn sqlite MOBILE_ID --app com.example.inventory --database inventory.db --mode snapshot

# 重新打开已经登记的数据库
janus connect SQLITE_ID
janus profile SQLITE_ID --json
janus disconnect SQLITE_ID
janus remove SQLITE_ID
```

| 参数 | 语义 |
| --- | --- |
| `MOBILE_ID` | `janus devices --mobile` 中的手机展示 ID 或唯一名称。缺省打开选择器，重名时必须消歧 |
| `--app` | Android 包名或 iOS Bundle ID。缺省列出可发现的应用和不可用原因 |
| `--database` | 列表中的逻辑库 ID 或唯一名称。重名时显示来源和可区分的相对位置，不接受任意宿主机或手机路径 |
| `--mode auto\|live\|snapshot` | 缺省 `auto`。`live` 只考虑两种实时方式，`snapshot` 只创建只读副本 |
| `--readonly` | 将本会话锁定为只读，禁用写入提权。省略时仍从只读开始，可在实时会话中申请写入 |

手机 ID 与数据库 ID 分离。`janus connect MOBILE_ID` 保留现有手机连接行为，`janus connect SQLITE_ID` 重新定位手机和库并重新探测。`janus connect` 的选择器把已登记数据库显示为 `database / sqlite`，附手机名和应用名。`remove` 只移除 Janus 登记与关联缓存，绝不删除手机上的数据库。非交互环境缺少必要参数、目标不唯一或必须确认时返回明确错误，不默认选择第一项或批准请求。

### 2.2 典型会话

```text
$ janus spawn sqlite
Select device       Android test phone · USB
Select application  Inventory · com.example.inventory
Select database     inventory.db · Flutter Bridge · Live · Read-only

[Janus] Connected to inventory.db on Android test phone.
[Janus] Live · Flutter Bridge · Read-only

sqlite[live:ro]> .tables
products   stores   sync_tasks
sqlite[live:ro]> .schema products
sqlite[live:ro]> SELECT id, name FROM products ORDER BY id LIMIT 2;
id  name
1   Sample A
2   Sample B
sqlite[live:ro]> .quit
```

如果只有快照可用，连接前解释原因、复制范围和预计大小，明确询问是否导入。成功后持续显示 `sqlite[snapshot:ro]>` 和采集时间。`.refresh` 获取新的一致性副本，失败保留旧副本与原时间戳，并给出失败原因。任何实时会话都不能中途变为快照。

| 命令 | 行为 |
| --- | --- |
| `.info`、`.databases` | 显示安全的目标信息、实际访问方式、权限、快照时间和可选择的逻辑库。库列表不授予跨库访问 |
| `.tables`、`.schema [TABLE]`、`.columns TABLE`、`.indexes TABLE` | 区分表和视图。建表语句逐字段缩进，索引、视图和触发器分块显示。字段列表中的 PK 是主键序号，0 表示不在主键中。索引来源区分显式索引、唯一约束和主键。JSON 保留原始定义和 PRAGMA 结果 |
| `.mode table\|json\|vertical` | 默认显示带边框表格，超过终端宽度时自动按记录纵向显示。`vertical` 固定纵向显示，SQL 末尾用 `\G` 替代分号可单次纵向显示。`json` 保留 NULL、整数、浮点数、文本和 BLOB 的类型信息 |
| `.refresh` | 实时模式刷新结构，快照模式重新采集。均不得自动重放上一条 SQL |
| `.write`、`.readonly` | 申请本会话写入权限或主动撤销。快照、锁定只读或缺少写入能力时拒绝 |
| `.export PATH` | 后续支持将最近一次有界结果显式导出，确认目的地和覆盖风险，不重新执行 SQL |
| `.quit`、`\q`、`exit` | 关闭会话、撤销授权、释放资源。Ctrl-C 优先取消当前请求 |

SQL 以分号结束，支持多行、引号和注释。点命令只在输入缓冲为空时解析。复用 MySQL 的交互结构和退出处理，SQLite 语句完整性与单语句检查交给 SQLite 解析器。禁用 `.shell`、`.load`、`.read` 等任意命令、扩展与文件入口。

## 3. 架构与代码落点

```mermaid
flowchart TD
    CLI["spawn sqlite / connect SQLITE_ID"] --> Pick["定位手机、应用与逻辑库"]
    Pick --> Plan["按目标和模式筛选能力"]
    Plan --> Gate["身份核验与用户授权"]
    Gate --> Owner["本机 SQLite 会话管理"]
    Owner --> Bridge["Flutter Bridge · Android / iOS"]
    Owner --> Native["Android Native · 应用调试身份"]
    Owner --> Snapshot["一致性快照 · Mac 只读引擎"]
    Bridge --> LiveDB["设备上的 SQLite"]
    Native --> LiveDB
    Snapshot --> Copy["受保护的临时副本"]
    CLI --> REPL["共享 SQL 终端"]
    REPL --> Owner
```

| 位置 | 复用与新增职责 |
| --- | --- |
| `internal/mobile`、`pkg/cli/mobile.go` | 复用设备发现、稳定展示 ID、通道和选择器。为 SQLite 增加独立能力判断，不沿用拒绝 iOS shell 的选择条件 |
| `pkg/cli/root.go`、`pkg/cli/agent.go`、`pkg/cli/mobile.go`、`internal/mobilecli/sqlite.go` | 增加 spawn 分发、参数补全、connect 路由、选择器和状态提示。接入 `--help`、两份手册及中英文说明 |
| `pkg/cli/mysql.go`、拟增 `internal/sqlrepl` | 抽取输入循环、结果呈现、取消和生命周期。保留 MySQL 现有 JSON、分号、退出和错误语义 |
| 拟增 `internal/mobilesqlite` | 目标解析、能力选择、授权、会话、SQLite 操作策略和错误码。子包 `bridge`、`android`、`snapshot` 各负责一种适配器 |
| `pkg/janus/contracts.go`、`internal/store`、`internal/deviceprofile` | 增加 SQLite 目标类型、身份校验、原子登记与离线结构缓存。与物理设备历史、MySQL 账户隔离 |
| `internal/database`、`internal/sessionserve` | 借鉴同用户进程通信、撤销和超时机制。SQLite 有独立的执行器和授权范围，不套用 MySQL 驱动或已连接 MySQL 的共享权限 |

Go 侧建议以以下接口分层。实际接口可在原型验证后调整。

```go
type Provider interface {
    Probe(context.Context, AppTarget) (Capabilities, error)
    Databases(context.Context, AppTarget) ([]Candidate, error)
    Open(context.Context, OpenRequest) (Session, error)
}

type Session interface {
    Info() SessionInfo
    Execute(context.Context, Statement) (ResultPage, error)
    Cancel(context.Context, string) error
    Close() error
}
```

`Probe` 只读取连接状态、调试能力和协议版本，不读取业务行、复制文件、停止应用或获取写权限。`Databases` 在应用级访问获准后返回候选库。`Open` 必须再次核对实际设备、应用实例、逻辑库和授权范围。`Execute` 只接受带请求 ID 的单条语句和类型化参数。快照创建、刷新、导出和授权变更走独立操作，不由任意 SQL 触发。

## 4. 能力探测和自动选择

### 4.1 身份与候选库

1. 从当前在线设备选择可验证通道，优先已授权 USB，其次已配对无线。以平台和稳定硬件身份绑定设备，缓存的 IP、端口和设备名称仅供展示。未授权或离线不建立会话。
2. 按平台获取可见应用。Android 同一包名位于不同用户或工作资料时必须区分。iOS 仅显示当前开发工具或应用桥接明确提供的目标。无法枚举时允许输入标识后验证，不能通过猜路径读取。
3. 为应用分别记录 `bridgeLive`、`nativeLive`、`consistentSnapshot`、`readSql`、`writeSql`、`cancel` 和 `encrypted` 等能力。每项携带来源、状态和原因。不能把“已安装应用”直接解释为“所有数据库均可访问”。
4. 汇总已授权来源的库清单。Bridge 可只注册部分库。只有逻辑 ID 或经核实的应用内相对路径一致时才合并，不能仅凭相同文件名合并。只有容器导出才能取得库列表时，先展示“需导出后选择”，确认后再执行。
5. 对用户选定的库计算可用方式。应用重装、身份无法复核、数据库替换或同名歧义需要重新选择，原授权不可复用。

### 4.2 选择规则

| 输入与观测 | 行为 |
| --- | --- |
| `auto` 或 `live`，Bridge 注册了目标且能执行受控查询 | 选 Bridge，保持实时语义 |
| Bridge 明确未接入、未运行或未注册该库，Android Native 可用 | 选 Native。若目标被应用明确标为禁止访问，立即停止 |
| 两种实时方式明确不可用，`auto` 且有一致性快照能力 | 显示原因、数据落盘范围和时间语义，获批后创建快照 |
| `live` 仅剩快照 | 返回 `LIVE_UNAVAILABLE`，不复制数据 |
| `snapshot` | 仅寻找一致性导出路径，可由 Bridge、Android 或开发容器提供。不得将实时执行冒充快照 |
| 用户取消、平台拒绝、应用拒绝、身份变化、协议认证失败 | 终止本次请求，不切换提供者 |
| 探测超时、协议异常、锁忙、设备断开 | 说明故障，允许用户主动重试。未知能力不当作“不支持” |
| 当前方式可读但不可写 | 保持当前会话只读，说明原因。不得因 `.write` 自动切换到不同库或不同执行器 |

优先级只用于打开新会话。进入终端后固定访问方式、应用实例和设备通道。重新连接需要重新探测，不能用历史快照填补断开的实时会话。

### 4.3 选择示例

同一台 Android 手机上的同一个应用可能同时提供三种结果。选择器应在用户确认库之前展示判断依据。

| 逻辑库 | 当前观测 | `auto` 决策 |
| --- | --- | --- |
| `inventory.db` | 已注册 Bridge，可执行受限 SQL，Native 也可用 | 通过 Bridge 实时查询 |
| `catalog.db` | Bridge 未注册，应用允许调试，独立执行器可打开 | 通过 Native 实时查询 |
| `archive.db` | 只有应用的一致性备份接口可用 | 请求复制授权，进入只读快照 |
| `accounts.db` | 应用明确拒绝调试访问 | 置灰并显示原因，不继续探测其他路径 |

若应用只能列出一个有界预览且技术上无法执行自由 SQL，标记为“仅预览”。只有应用明确允许其他访问方式时，才可为此库继续匹配支持 SQL 的提供者。

## 5. 三种适配器的实现

### 5.1 Flutter Bridge 实时访问

适用于可修改的 Flutter Debug 应用。建议提供独立包 `janus_sqlite_bridge`，由应用在数据库初始化完成后显式登记可调试的库，并在关闭或切换账号时注销。以下仅为拟议 API。

```dart
if (kDebugMode) {
  JanusSQLiteBridge.register(
    id: 'inventory',
    name: 'inventory.db',
    database: database,
  );
}
```

- **发现与通信**　通过受信任的 Flutter 调试工具链定位指定设备上的 VM Service，使用 [Dart Service Extension](https://api.dart.dev/dart-developer/registerExtension.html) 注册 `ext.janus.sqlite.*`。每个 isolate 独立注册，协调端核对应用、isolate、注册代次与库 ID。不能把主机上第一个调试端口当成目标。iOS 真机的服务发现和端口转发需单独验证。
- **授权**　Bridge 只在显式启用的 Debug 构建注册。应用端确认连接目标及只读范围，写入另行确认。使用短期一次性挑战、会话密钥和递增请求序号绑定客户端，拒绝重放。调试连接地址、令牌和挑战响应不得出现在日志、参数或历史中。VM Service 本身具备强调试能力，只适用于可信调试环境，不把扩展授权当成对任意调试器的隔离。
- **执行**　Bridge 在数据库所属 isolate 内通过应用提供的受控执行器串行操作。遵守应用现有事务队列，不能在应用事务内反向调用同一数据库造成等待。不给交互用户跨多轮输入长期占用业务事务。应用关闭、热重启、注销或切换账号立即使句柄失效。
- **只读保证**　[sqflite 的 openDatabase](https://pub.dev/documentation/sqflite/latest/sqflite/openDatabase.html) 默认按路径复用单实例，再次打开时新参数可能不生效。禁止在业务连接上全局切换 `query_only` 或替换其授权回调。若需要任意只读 SQL，应用必须提供可独立限定权限的专用连接或原生受控执行器。仅注册普通 `Database` 且无法可靠限制 SQL 时，只提供预定义元数据或有界预览，不宣称具备 `readSql`。选择器应在打开终端前说明限制。
- **加密数据库**　只有应用提供兼容执行器并显式授权时才可访问已解锁的库。密钥留在应用内。加密文件不能交给普通 SQLite 引擎尝试读取，禁止自动导出解密副本。
- **构建隔离**　按 [Flutter 构建模式](https://docs.flutter.dev/testing/build-modes) 做编译期隔离。Release 构建不得包含可调用的调试入口，CI 需覆盖无注册和无监听检查。

### 5.2 Android Native 实时访问

适用于没有 Bridge 的可调试应用。以经过用户选择和验证的设备、Android 用户与包名为目标，通过 ADB 的应用调试授权执行。Android [run-as 实现](https://android.googlesource.com/platform/system/core/+/master/run-as/run-as.cpp) 会检查应用是否可调试。系统拒绝时直接报告限制。

1. 在授权范围内枚举应用数据库目录和应用明确声明的其他位置。按 SQLite 文件头和打开结果识别数据库，排除 `-wal`、`-shm`、`-journal` 与非数据库文件，拒绝路径穿越和符号链接越界。
2. 探测设备上能否运行可信、版本兼容的受控 SQLite 执行器。不能假定系统带有 `sqlite3`，也不能假定可在应用数据目录执行新二进制。提供辅助程序前需验证 CPU 架构、Android 版本、执行策略与完整性，获得用户同意并约定清理。设备策略阻止执行时禁用该能力。
3. 通过绑定设备的独立进程与标准输入输出传递有长度上限的结构化请求。固定启动参数，SQL 和参数不进入 shell 命令行。普通 `sqlite3` 交互 shell 支持元命令，不能直接作为受限执行器。
4. 从只读、只打开已存在文件的连接开始。按需设置有界锁等待，遇到 `SQLITE_BUSY` 或 `SQLITE_LOCKED` 提示用户。写入支持需先确认应用架构、触发器、加密方式和缓存一致性；应用需要业务通知时只开放 Bridge 写入。
5. 应用外的连接看不到其他连接尚未提交的事务，外部修改也可能不触发应用的内存缓存刷新。`.info` 标明“独立连接”。Android 原生方式不依赖应用正在前台，但必须核对安装实例和文件身份。

[Android Database Inspector](https://developer.android.com/studio/inspect/database) 可作为交互体验和平台限制的参考。其支持范围不能直接作为 Janus 执行器可用性的依据。

### 5.3 Snapshot 一致性快照

快照是受保护的本机临时副本。Janus 不允许将修改过的副本整体覆盖回手机。

| 条件 | 采集方式 |
| --- | --- |
| 应用或受控执行器可以安全导出 | 优先使用 [SQLite Online Backup API](https://sqlite.org/backup.html)。支持时可由提供者在受控目录执行 [VACUUM INTO](https://sqlite.org/lang_vacuum.html)，明确空间要求及无显式主键时的 rowid 风险 |
| 只能访问应用文件 | 先取得一致性保障，例如应用配合关闭所有写入、完成 checkpoint 并关闭数据库，或平台提供一致的文件系统快照。需停止应用时单独确认 |
| iPhone 允许开发容器导出 | 优先应用定向导出。其次使用当前工具链允许的开发容器导出，或由用户选择已导出的容器。不得假设所有 iOS、Xcode 组合都存在可自动化导出接口 |
| 无法证明一致性、来源被拒绝或密钥不可用 | 拒绝生成可查询快照，说明缺失能力 |

**WAL 规则**　[SQLite 将 WAL 视为数据库持久状态的一部分](https://sqlite.org/wal.html)。存在未合并提交时遗漏 WAL 会丢失已提交数据。运行期间先后复制主文件、WAL 和 SHM 仍可能产生时间错位。SHM 是可重建的共享索引，不用它证明一致性。恢复或重建只能在隔离的临时工作目录进行，不改源库，也不能对活动文件盲用 `immutable=1`。

**iOS 边界**　遵守 [Apple 应用沙箱](https://support.apple.com/en-ie/guide/security-pdf/sec15bfe098e/1/web/1) 和 [Xcode 开发容器访问条件](https://developer.apple.com/documentation/xcode/customizing-the-build-schemes-for-a-project)。容器可能包含其他业务数据，若工具只能导出整个容器，确认框应明确告知范围，拒绝后停止。容器导出本身不证明 SQLite 一致性。仅处理授权的库及恢复所需伴随文件，不扫描钥匙串或其他应用。

**本机生命周期**　创建当前用户独占的随机目录，目录权限 `0700`，文件权限 `0600`。检查剩余空间、来源、容器路径及解压上限。完成必要恢复后用隔离的只读引擎打开，执行有界完整性检查。完整性检查不能替代采集时的一致性保障。新快照验证完成后原子切换，随后清理旧副本。失败、退出、撤销与下次启动时清理 Janus 自建的临时文件。用户手动提供的容器或显式导出文件不在自动删除范围。

## 6. 会话协议与访问控制

### 6.1 统一语义

各适配器共享操作语义，允许不同传输。Bridge 使用 VM Service RPC，Android 执行器使用有帧边界的进程通信，快照通过本机 SQLite 接口执行。不同设备间不共享会话或令牌。

| 操作 | 必要字段与结果 |
| --- | --- |
| `capabilities`、`databases` | 协议版本、应用实例、候选库、实时与快照能力、SQL 权限和限制 |
| `open` | 目标标识、数据库 ID、模式、授权范围、挑战绑定。返回会话 ID、实际提供者、只读状态、过期时间、实例代次 |
| `query` | 会话 ID、唯一请求 ID、单条 SQL、类型化参数、行数与字节上限、超时。返回列定义、有序行、截断标记和耗时 |
| `execute` | 同上，额外要求本会话的写授权。返回受影响行数和已知提交状态 |
| `cancel`、`close` | 按请求 ID 尝试中断，按会话 ID 撤销并清理。重复关闭应安全 |
| `refresh` | 快照重新采集或实时结构刷新。返回新的观测时间与代次，旧结果不可混用 |

建议初始限制为单条 SQL 256 KiB、每次 500 行或 2 MiB、查询超时 10 秒、空闲 15 分钟。按先达到的上限停止，显示截断状态。以上为待真机压测的默认值。BLOB 默认仅展示长度和受限预览，64 位整数避免 JSON 精度丢失，重复列名使用列数组和有序值数组表示。所有不可信文本显示前过滤终端控制字符，查询正文和结果默认不落日志。

**协议示例**　以下为应用层逻辑请求与响应，省略传输层认证信息。VM Service 适配器负责把参数序列化到扩展支持的字段，并绑定实际 isolate。会话 ID 单独出现时不具备访问权限。

```json
{
  "version": 1,
  "requestId": "req-17",
  "sessionId": "session-demo",
  "generation": 3,
  "method": "query",
  "params": {
    "sql": "SELECT id, name FROM products WHERE id = ?",
    "args": [{"type": "integer", "value": "1"}],
    "maxRows": 10,
    "timeoutMs": 3000
  }
}
```

```json
{
  "version": 1,
  "requestId": "req-17",
  "generation": 3,
  "result": {
    "columns": ["id", "name"],
    "rows": [[{"type": "integer", "value": "1"}, {"type": "text", "value": "Sample A"}]],
    "truncated": false,
    "elapsedMs": 4
  }
}
```

每个会话按序执行，一次只允许一条在途 SQL，取消和撤销有独立控制路径。执行端取客户端限制与服务端上限的较小值。旧代次或其他请求的响应一律丢弃。超时只代表调用方停止等待，不能推断写入已回滚。

### 6.2 只读与写入

- **默认只读**　使用只读打开标志、受限函数集、语句编译授权和结果限制。支持时启用防御模式并关闭扩展加载。只允许单条受控读取、必要的结构查询和经审核的只读 PRAGMA。不能仅依靠 `SELECT` 前缀或 [sqlite3_stmt_readonly](https://sqlite.org/c3ref/stmt_readonly.html) 判定，函数和虚表可能有副作用。
- **执行端强制**　使用 [sqlite3_set_authorizer](https://sqlite.org/c3ref/set_authorizer.html) 或等效的执行端约束，检查编译后尾部是否有额外语句。拒绝 `ATTACH`、`DETACH`、任意文件访问、扩展加载、危险 PRAGMA、越权触发器及未批准的自定义函数。提供者不能落实限制时不开放自由 SQL。
- **写入授权**　仅实时库可申请。`.write` 展示手机、应用、数据库、操作范围和期限，由本机原生窗口确认；Bridge 同时检查应用端许可。首版写入只开放单条 `INSERT`、`UPDATE`、`DELETE`，DDL、显式跨请求事务和批量脚本留待独立评审。提交前由执行端复核会话和数据库身份，必要时对全表修改再次确认。
- **不重放**　请求 ID 用于关联与去重。发出写请求后断线、取消超时或响应丢失，若无法证明回滚则返回 `WRITE_OUTCOME_UNKNOWN`。禁止自动重试或改用另一条通道，用户重新连接核对结果后再决定。
- **撤销**　权限绑定当前用户、客户端连接、物理设备、应用安装实例、数据库、提供者和会话代次。`.readonly`、主动撤销、空闲到期、设备断开或身份变更使旧授权失效。结束未提交事务并释放锁，无法确认提交结果时保留未知状态。Bridge 断开还需在应用端超时撤销。
- **Agent 隔离**　人工连接不自动授予 Agent 查询能力。后续 `janus session serve` 需要独立资源类型、原生租约、作用域和撤销检查，首期禁止将任意 SQLite SQL 转发给 Agent。

### 6.3 登记与缓存

成功打开后才登记。保存目标 ID、显示名、手机稳定身份引用、平台和用户空间、包名或 Bundle ID、可验证的安装标识、逻辑库 ID、模式偏好及最近成功提供者。库的绝对容器路径、临时端口、调试服务 URI、密码、密钥、授权令牌和快照内容不写入登记。

建议在 Janus 根目录下单独使用 `sqlite/targets.json`，按现有存储的所有者检查、进程锁和原子替换规则管理。现有 `devices.json` 严格校验字段，独立文件可以避免旧版 CLI 因未知结构无法加载原有设备。使用 `database:<UUID>` 作为内部标识，置于跨类型统一冲突检查下。列表合并时显示 UUID，跨类型名称冲突要求用户明确选择。

`janus profile SQLITE_ID --json` 离线读取最近一次获准采集的数据库版本、表与列、索引、能力、来源和观测时间。可识别的应用重装、数据库替换或账号空间变化使旧缓存失效。默认不缓存行、查询参数、DDL 中的敏感默认值或原始错误。刷新需重新确认当前身份和访问能力。删除手机历史不能删除手机数据或把库绑定到另一台同名手机。

## 7. 错误诊断与恢复

错误包含固定错误码、已确认的阶段、失败原因、可选恢复操作和是否允许重试。未执行的阶段明确显示“未尝试”。不转发原始设备日志、调试地址、凭据或数据库行。

| 错误码 | 处理 |
| --- | --- |
| `DEVICE_OFFLINE`、`DEVICE_UNAUTHORIZED` | 停止，提示重新连接或在设备上完成授权 |
| `AMBIGUOUS_TARGET`、`TARGET_CHANGED` | 显示脱敏候选信息，要求重新确认手机、应用或数据库 |
| `APP_NOT_DEBUGGABLE`、`BRIDGE_UNAVAILABLE` | 说明应用构建或 Bridge 条件，只有明确缺少能力时才允许继续选择 |
| `ACCESS_DENIED`、`APPROVAL_CANCELLED` | 本次流程终止，不另选提供者 |
| `LIVE_UNAVAILABLE`、`SQL_EXECUTOR_UNAVAILABLE` | 说明现有能力，用户可选择受支持的其他模式 |
| `SNAPSHOT_INCONSISTENT`、`SNAPSHOT_TOO_LARGE` | 清理失败副本，保留已有有效快照，建议应用定向导出或释放空间 |
| `ENCRYPTED_DB_UNSUPPORTED` | 提示在应用内提供兼容执行器，不索取密钥 |
| `READ_ONLY`、`SQL_NOT_ALLOWED` | 指明权限或语句限制，拒绝执行 |
| `SQLITE_BUSY`、`SQLITE_LOCKED` | 有界等待后返回，不强制解锁、不终止应用 |
| `SESSION_EXPIRED`、`TRANSPORT_LOST` | 停止接收请求，撤销授权，清理临时资源。重新选择后建立新会话 |
| `WRITE_OUTCOME_UNKNOWN` | 显示原请求 ID 和目标，提示核对提交结果，优先于通用断线提示 |

例如，在 iPhone 上明确请求实时会话，应用未注册 Bridge，但开发容器有条件可导出时，CLI 保持 `live` 约束。

```text
LIVE_UNAVAILABLE · Cannot open a live SQLite session.
  Device          Connected
  Application     Identified
  Flutter Bridge  No registered database
  Native live     Unavailable on iOS
  Snapshot        Requires container export approval

No files were copied. Choose --mode snapshot to request a read-only copy.
```

## 8. 分阶段交付

| 阶段 | 交付 | 完成条件 |
| --- | --- | --- |
| P0 能力验证 | 两端最小样例、版本矩阵与风险清单 | 记录 Android 调试身份下执行器可行性、iOS 开发容器可导出范围、Flutter 真机调试服务发现与受控 SQL 能力。无法验证的组合标记未知 |
| P1 统一入口和 Android 快照 | 设备、应用、库选择，适配器契约，快照、只读终端、结构查询、刷新与清理 | 能查询含未合并 WAL 的一致性副本。离线、拒绝和复制失败均有明确提示。MySQL 原有行为通过回归 |
| P2 Android Native | 独立连接实时读取、锁处理、能力自动选择 | 真机证明执行权限、库身份和实时性。按机型启用能力，无法验证的系统不宣称支持 |
| P3 Flutter Bridge | Android 与 iPhone 调试应用接入，指向指定 isolate 的实时会话，应用侧撤销 | 两端通过多库选择、重启失效、边界访问和 Release 禁用测试。先交付受控读取 |
| P4 完整交付 | iPhone 快照、统一登记、重连、离线 Profile 和受控写入 | 三条路线通过选择矩阵。写入仅对通过事务、断线和应用一致性验收的提供者启用 |
| 后续可选 | Agent 只读租约、结果导出、更多原生框架与加密库适配 | 单独评审权限、数据保留和兼容性，不作为首期交付前提 |

**P0 需要验证的决策**

- Mac 端快照引擎需支持取消、编译授权、只读打开和双架构打包。当前 [Makefile](../Makefile) 的通用构建对两个 Go 架构都使用 `CGO_ENABLED=0`。优先验证可满足授权要求的纯 Go 实现，备选为独立签名的原生 SQLite 辅助程序。后者需同时纳入签名、公证、安装和完整性测试。
- Android 必须验证执行器能否在应用身份下运行。Flutter 需要验证实际使用的 sqflite 版本能否提供独立、可限制的执行入口。
- iOS 先验证 Xcode 开发容器和应用定向导出，再决定哪些步骤能自动化。任一关键条件不满足时仅关闭对应能力，禁止以无约束 SQL 或不一致文件复制替代。

## 9. 验收矩阵

以下为计划用例。执行结果见第 11 节。仅使用获准的测试应用和合成数据。按项目移动测试规范明确选择设备，记录系统、工具链、应用版本和实际提供者。真机结果应与模拟提供者测试分开报告。

| 编号 | 场景 | 可观察的通过条件 |
| --- | --- | --- |
| A01 | 两台同名手机，单台同时有 USB 和无线 | 不串设备，可靠识别的同一设备合并，连接固定在选定通道 |
| A02 | 同一应用有两个同名库，Bridge 只注册一个 | 分别展示来源，逐库选择。重名无法消歧时不自动打开 |
| A03 | Android 同时支持三种方式 | `auto` 选择 Bridge，`live` 保持实时，`snapshot` 仅在同意后复制 |
| A04 | Android 未集成 Bridge，可用调试执行器 | Native 能读取应用新提交的记录，未提交记录不应作为已提交结果返回 |
| A05 | iPhone Debug 应用接入 Bridge，随后热重启 | 原会话和权限失效。重新进入后绑定新 isolate 并重新授权 |
| A06 | iPhone 仅允许开发容器导出 | `live` 明确失败，`auto` 先询问，拒绝后无副本；批准后出现只读快照及采集时间 |
| A07 | 应用拒绝访问、设备断开、Bridge 超时 | 不改走 Native 或 Snapshot，不读取其他应用 |
| A08 | WAL 有未合并提交，随后源库变化 | 首次快照包含已提交记录，刷新前内容稳定，刷新失败仍能读旧副本 |
| A09 | 普通只读、锁定只读、加密库和危险语句 | 未授权写入及越界访问均被拒绝。无兼容执行器时不打开加密库 |
| A10 | 写入已发送，提交回执前断线 | 执行次数至多一次，提示结果未知，重连不会重放 SQL |
| A11 | 两个相同名称的应用实例或应用重装 | 不沿用旧授权和旧数据库身份；Profile 不混淆来源 |
| A12 | 大结果、大 BLOB、超时、锁冲突与异常退出 | 响应受限，取消及时，原应用可继续操作。下次启动回收残留临时文件 |
| A13 | 旧 Janus 设备清单、MySQL 会话及手册补全 | 原有 SSH、MySQL、Agent 和手机入口行为不变；SQLite 接入不要求迁移 MySQL 账户 |
| A14 | Flutter Release、调试会话重放、Agent 未授权访问 | Release 无调试入口，旧请求和无租约调用均不能读取或修改数据库 |

## 10. 评审结论

统一对外提供 `janus spawn sqlite` 和 `janus connect SQLITE_ID`。三种方式使用同一套目标选择、状态呈现和授权规则。优先验证 **指定设备、应用与数据库能否被可靠识别，以及访问范围能否在执行端真正受限**。具备这两项条件后，再开放实时读写。真机验证之前，不对未测试的 Android、iOS 或 Flutter 版本承诺可用性。

## 11. 开发版实现与真机验收记录

**2026-12-15 · 仅本地验收**　验收使用隔离的 Janus 登记目录。Android M2012K11C（Android 13，arm64-v8a）与 iPhone XR（iOS 18.7.12）均使用 USB。工具链包括 Flutter 3.44.7、sqflite 2.4.6、sqlite3 3.3.3、Xcode 27.3 和 Go 1.26.5。应用为 `dev.janus.janussqlite` 1.0.0+1，数据库仅含合成样例。未读取业务应用数据。

### 11.1 复现

见 [Flutter 包和样例工程说明](../flutter/janus_sqlite_bridge/README.md)。在 Janus 仓库执行以下命令。本地开发与验收统一使用 `./build/bin/janus`，保留 Homebrew 安装。

```sh
make build
./build/bin/janus devices --mobile
./build/bin/janus spawn sqlite MOBILE_ID --app dev.janus.janussqlite --database inventory --mode auto --readonly
./build/bin/janus spawn sqlite MOBILE_ID --app dev.janus.janussqlite --database inventory --mode snapshot
./build/bin/janus spawn sqlite ANDROID_ID --app dev.janus.janussqlite --database catalog.db --mode live
```

```sql
.tables
.columns products
.indexes products
SELECT id, name FROM products ORDER BY id;
.mode json
SELECT NULL, 9223372036854775807, x'ABCD';
.refresh
.quit
```

### 11.2 实际结果

无参数交互入口也已实测。选择手机和应用后，库选择器同时显示了 inventory.db 的 flutter 路径与 catalog.db 的 android 路径。选择 inventory.db 后 .databases 和 SELECT count(*) 均可用。

| 路径 | 真机观测 |
| --- | --- |
| Android Bridge | `auto` 返回 `flutter`。初次两条记录。ARTEMIS 观察样例并点击 Add row，页面显示 3。同一连接立即读出第三条 Sample C。拒绝 UPDATE 和多语句。 |
| Android Native | 系统不带 sqlite3 命令。系统拒绝从共享临时目录执行。通过应用自己的 code_cache、run-as 和 SHA-256 校验启动独立执行器，读到 catalog.db 两条记录。拒绝 UPDATE、ATTACH 和锁定会话提权。退出后检查无执行器与备份残留。 |
| Android Snapshot | 通过原生 Online Backup 读取 catalog.db 并刷新。另用应用导出验证 inventory.db，发布前快照两条，ARTEMIS 点击 Publish snapshot 后原会话仍为两条，执行 .refresh 后三条。 |
| iPhone Bridge | Xcode 调试启动，按 Bundle ID 发现 Bonjour 服务并使用指定 UDID 的 USB 转发。读取 products、product_name 索引及两行数据。DELETE 被拒绝，重新查询仍为两行。profile --refresh 获取了结构。 |
| iPhone Snapshot | 原库为 4 KB，旁有 WAL。只导入应用 VACUUM INTO 的 16 KB 独立导出，校验摘要后获得两条已提交记录。验证刷新、NULL、int64、BLOB 与禁止写入。 |
| 撤销与登记 | Android 应用撤销后，旧会话返回 TARGET_CHANGED。新 live 会话返回 LIVE_UNAVAILABLE。auto 未获复制同意时停止。devices、connect、离线 profile --json 验证成功。disconnect 使活跃会话失效。remove 后登记消失，手机 catalog.db 保留。 |
| 签名开发版 | macOS 强化运行时拒绝 JIT。改用受限内存的解释器后重连与快照查询成功。macOS arm64 实机执行，x86_64 仅交叉编译。 |
| 回归与构建隔离 | 全量 Go 测试、go vet、SQLite 子包竞态测试和 Flutter 静态分析通过。Android Release APK 的 AOT 库中未找到 Bridge 方法名和清单名。未在设备上运行 Release。 |

### 11.3 当前边界

- Android Native 仅面向当前 Android 用户的可调试 arm64 应用，要求可在 code_cache 执行经核验的程序。设备策略禁止时停止。清单外只枚举 databases 下可安全表示的常规 SQLite 文件。加密库、任意路径和跨用户直读均不提供。
- iPhone 仅支持可访问的开发容器及应用明确提供的 Janus 清单与导出。尚未覆盖普通商店应用、通用容器恢复或未接入的 iOS 库。USB Bonjour 发现依赖本地网络权限和 iproxy。首次调试启动遇到过超时及传输中断，重新建立独立会话后成功。未验证长时间后台可靠性。
- Android Bridge 使用随包的调试启动脚本。若无启动脚本，只有应用允许的原生或快照方式可用。Flutter 使用独立受限读连接。普通 sqflite 连接不提供写授权。执行器或应用主动拒绝时不自动重试。取消实时请求可能直接关闭连接。
- 写入能力仅在应用显式声明兼容且通过本机单独确认的 Android 原生通道上开放。授权后单条 DML、触发器拒绝、附加库拒绝、重放拒绝有本机测试。真机只验证拒绝路径，未在真机批准写入或模拟提交回执丢失。不能据此宣布 A10 通过。
- 离线缓存最多记录前 32 张表的结构名称，超限标记 partial。应用导出产生的设备端文件由应用管理。Mac 快照退出时清理，异常残留下次创建快照时回收。
- A01 同名多设备、A02 同名多库、A04 未提交事务、A05 XR 热重启、A06 XR 仅导出、A07 物理拔线、A08 刷新故障、A09 加密库、A11 重装、A12 锁冲突与压力边界、A14 iOS Release 仍需专项真机回归。Agent 租约与 .export 属于后续范围。
