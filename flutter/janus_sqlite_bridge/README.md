# Janus SQLite Bridge

适用于自有 Flutter Debug 应用的受限只读查询。数据库由应用逐个登记。Janus 仅在指定设备、应用、运行代次和 isolate 匹配时调用 `ext.janus.sqlite.rpc`。调试器具有很高的权限，只在受信任的开发环境使用。

## 准备构建

在应用根目录将本包作为本地依赖，参考 [样例 pubspec](example/pubspec.yaml)。`sqlite3` 3.3.3 默认预编译库省略了 `sqlite3_set_authorizer` 和 `sqlite3_progress_handler`。必须使用包含这两个函数的 SQLite。将样例的 `hooks.user_defines.sqlite3` 配置复制到应用的根 pubspec，指定已校验的 `sqlite3.c`，关闭默认裁剪。该配置会影响整个应用所用的 Dart sqlite3 原生资产，建议用于专用调试工程。先确认加密库、既有 sqlite3 依赖和 SQLite 编译选项兼容。

真机验收使用 [SQLite 官方 amalgamation](https://www.sqlite.org/download.html) 3.55.0。下例从应用根目录准备同一版源码，已存在的文件不会被覆盖。

```sh
python3 - <<'PY'
import hashlib, io, urllib.request, zipfile
url = "https://www.sqlite.org/2026/sqlite-amalgamation-3550000.zip"
data = urllib.request.urlopen(url, timeout=360).read()
if hashlib.sha3_256(data).hexdigest() != "d1ae05ff834bde94ce8d795034d3727ea12fae09711b96703539ba580b824214":
    raise SystemExit("Unexpected archive digest")
with zipfile.ZipFile(io.BytesIO(data)) as archive, open("sqlite3.c", "xb") as output:
    output.write(archive.read("sqlite-amalgamation-3550000/sqlite3.c"))
PY
flutter pub get
```

## 应用接入

```dart
if (kDebugMode) {
  await JanusSQLiteBridge.register(
    app: 'com.example.inventory',
    databases: {'inventory': database.path},
    identity: installationAndDatabaseGeneration,
    approve: (id) => confirmReadOnlyOnDevice(id),
  );
}
```

- `identity` 由应用生成，换账号、替换数据库或重装时改变。不得传入密钥。每次注册替换之前的清单。
- `approve` 在应用内确认本次访问。样例自动同意的范围仅限合成数据，实际应用应向用户说明数据库和只读范围。主动撤销调用 `JanusSQLiteBridge.revoke()`。关闭数据库、注销账号前调用 `await JanusSQLiteBridge.unregister()`。
- 查询使用独立只读连接，不共享业务事务。业务端应在注册前确认并发访问与锁语义兼容，避免在业务写事务中调用导出。拒绝未经批准的函数、虚表、附加数据库及多语句。
- 只有显式指定 `export: {'inventory'}` 才会在应用 Documents 生成 `janus-inventory.sqlite`。生成时使用 `VACUUM INTO`，没有显式主键的表可能重新分配 rowid。应用重新发布后，终端执行 `.refresh` 才能切换到新导出。应用负责导出文件的生命周期。可用 `snapshotOnly` 关闭指定库的实时通道。
- 默认禁止独立写入。确认独立写入不破坏业务一致性后，应用可在 `allowIndependentAndroidWrites` 声明允许独立 DML 的 Android 库。只有通过 Android 原生通道打开且通过 Mac 原生确认的会话可以写。Bridge 本身、快照和 `--readonly` 会话始终只读。

## 启动调试

[样例入口](example/lib/main.dart) 使用包名 `dev.janus.janussqlite`。可用 `flutter create --platforms android,ios --org dev.janus --project-name janussqlite` 在独立空目录生成平台工程，放入样例的 pubspec 和 main.dart，把 path 依赖改为本包实际路径。按本机 Xcode 设置签名与部署版本。本次 XR 使用 iOS 15 部署下限。

在应用工程中运行转交脚本。它只向当前用户的本地套接字转交 Flutter 返回的调试地址，不打印地址、认证信息或应用日志。

```sh
python3 /path/to/janus_sqlite_bridge/run.py DEVICE_SERIAL dev.janus.janussqlite
# 对已运行的 Android Debug 构建，可改用 attach
python3 /path/to/janus_sqlite_bridge/run.py DEVICE_SERIAL dev.janus.janussqlite attach
```

iPhone 真机也可通过 Xcode 启动调试，在手机上允许本地网络，保持 USB 连接。Janus 使用指定 Bundle ID 的 Bonjour 记录及 `iproxy` 连接已选 UDID。需要 Xcode CoreDevice 允许访问应用开发容器。若 Xcode 27 调试停在 LLDB，可仅对本次启动设置 `FLUTTER_LLDB_DEBUGGING=false`。更换 SQLite 编译配置后检查实际安装的 Runner.app 的 sqlite3.framework，确保没有复用旧产物。

在另一个终端进入 Janus。

```sh
janus spawn sqlite MOBILE_ID --app dev.janus.janussqlite --database inventory --mode auto
janus spawn sqlite MOBILE_ID --app dev.janus.janussqlite --database inventory --mode snapshot
# 仅 Android，未注册的原生库
janus spawn sqlite MOBILE_ID --app dev.janus.janussqlite --database catalog.db --mode live
```

重新连接时会重新确认实例。调试连接断开或热重启后应重新打开会话。正常退出使用 `.quit`。应用可以主动撤销意外断开后仍在等待超时的会话。
