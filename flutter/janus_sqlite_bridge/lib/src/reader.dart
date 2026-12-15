import 'dart:convert';
import 'dart:ffi';
import 'dart:typed_data';

import 'package:ffi/ffi.dart';
import 'package:sqlite3/sqlite3.dart';

// Use the same native asset as the dedicated sqlite3 connection, never the
// platform sqflite handle. Missing symbols fail closed.
const _asset = 'package:sqlite3/src/ffi/libsqlite3.g.dart';
typedef _Auth = Int32 Function(Pointer<Void>, Int32, Pointer<Utf8>,
    Pointer<Utf8>, Pointer<Utf8>, Pointer<Utf8>);
typedef _Progress = Int32 Function(Pointer<Void>);

@Native<Int32 Function(Pointer<Void>, Pointer<NativeFunction<_Auth>>, Pointer<Void>)>(
    assetId: _asset, symbol: 'sqlite3_set_authorizer')
external int _authorize(Pointer<Void> db, Pointer<NativeFunction<_Auth>> fn, Pointer<Void> data);
@Native<Void Function(Pointer<Void>, Int32, Pointer<NativeFunction<_Progress>>, Pointer<Void>)>(
    assetId: _asset, symbol: 'sqlite3_progress_handler')
external void _progress(Pointer<Void> db, int steps, Pointer<NativeFunction<_Progress>> fn, Pointer<Void> data);
@Native<Int32 Function(Pointer<Void>, Int32, Int32)>(
    assetId: _asset, symbol: 'sqlite3_limit')
external int _limit(Pointer<Void> db, int category, int value);

int _policy(Pointer<Void> data, int op, Pointer<Utf8> a, Pointer<Utf8> b,
    Pointer<Utf8> schema, Pointer<Utf8> origin) {
  if (schema != nullptr && schema.toDartString() != 'main') return 1;
  if (op == 20 || op == 21 || op == 33) return 0;
  if (op == 19 && a != nullptr) {
    final key = a.toDartString().toLowerCase();
    if (b == nullptr && const {'user_version','schema_version'}.contains(key)) return 0;
    if (b != nullptr && const {'table_info','index_info','index_list'}.contains(key)) return 0;
  }
  if (op == 31 && b != nullptr && const {
    'count','sum','total','min','max','avg','abs','round','coalesce','ifnull','nullif',
    'length','lower','upper','substr','substring','trim','hex','typeof','date','time',
    'datetime','strftime','like','glob','sqlite_version','group_concat','replace','instr','json_extract'
  }.contains(b.toDartString().toLowerCase())) return 0;
  return 1;
}

Map<String, Object> _cell(Object? value) {
  if (value == null) return {'type': 'null'};
  if (value is Uint8List) {
    return {'type':'blob', 'size':value.length,
      'value':value.take(32).map((b) => b.toRadixString(16).padLeft(2, '0')).join()};
  }
  return {'type': value is int ? 'integer' : value is double ? 'float' : 'text',
    'value': value.toString()};
}

Map<String, dynamic> readSQLite(String path, String sql) {
  if (utf8.encode(sql).length > 262144 || sql.contains('\x00')) throw StateError('SQL_NOT_ALLOWED');
  final clock = Stopwatch()..start();
  final db = sqlite3.open(path, mode: OpenMode.readOnly);
  final auth = NativeCallable<_Auth>.isolateLocal(_policy, exceptionalReturn: 1);
  final progress = NativeCallable<_Progress>.isolateLocal(
    (Pointer<Void> _) => clock.elapsedMilliseconds > 9000 ? 1 : 0, exceptionalReturn: 1);
  try {
    db.execute('PRAGMA query_only=ON; PRAGMA trusted_schema=OFF; PRAGMA temp_store=MEMORY; PRAGMA busy_timeout=750');
    _limit(db.handle.cast<Void>(), 0, 2097152);
    _limit(db.handle.cast<Void>(), 2, 256);
    _limit(db.handle.cast<Void>(), 3, 100);
    _limit(db.handle.cast<Void>(), 4, 32);
    if (_authorize(db.handle.cast<Void>(), auth.nativeFunction, nullptr) != 0) throw StateError('SQL_NOT_ALLOWED');
    _progress(db.handle.cast<Void>(), 1000, progress.nativeFunction, nullptr);
    final statement = db.prepare(sql, vtab: false, checkNoTail: true);
    try {
      if (!statement.isReadOnly || statement.parameterCount != 0) throw StateError('SQL_NOT_ALLOWED');
      final cursor = statement.selectCursor();
      final rows = <List<Map<String, Object>>>[];
      var budget = 2096896 - utf8.encode(jsonEncode(cursor.columnNames)).length;
      var truncated = false;
      while (cursor.moveNext()) {
        if (rows.length >= 500) { truncated = true; break; }
        final row = <Map<String, Object>>[];
        for (final value in cursor.current.values) {
          final cell = _cell(value);
          budget -= utf8.encode(jsonEncode(cell)).length + 3;
          if (budget < 0) { truncated = true; break; }
          row.add(cell);
        }
        if (truncated) break;
        rows.add(row);
      }
      return {'columns': cursor.columnNames, 'rows': rows, 'truncated': truncated};
    } finally {
      statement.close();
    }
  } finally {
    db.close();
    progress.close();
    auth.close();
  }
}
