import 'dart:async';
import 'dart:convert';
import 'dart:developer';
import 'dart:io';
import 'dart:isolate';
import 'dart:math';

import 'package:crypto/crypto.dart';
import 'package:flutter/foundation.dart';
import 'package:path_provider/path_provider.dart';
import 'package:sqlite3/sqlite3.dart';

import 'src/reader.dart';

String _nonce() {
  final rng = Random.secure();
  return base64Url.encode(List.generate(24, (_) => rng.nextInt(256)));
}

class JanusSQLiteBridge {
  JanusSQLiteBridge._();
  static final _sources = <String, String>{};
  static final _entries = <Map<String, dynamic>>[];
  static String _generation = '', _app = '', _session = '', _selected = '';
  static int _sequence = 0;
  static Timer? _timer;
  static bool _registered = false, _busy = false;
  static late Future<bool> Function(String) _approve;

  static void revoke() {
    _timer?.cancel();
    _session = '';
    _selected = '';
    _sequence = 0;
  }

  static Future<void> unregister() async {
    if (!kDebugMode) return;
    revoke();
    _generation = '';
    _sources.clear();
    _entries.clear();
    final dir = await getApplicationDocumentsDirectory();
    final file = File('${dir.path}/janus-sqlite.json');
    if (await file.exists()) await file.delete();
  }

  // identity must change on database replacement or account switch.
  static Future<void> register({required String app, required Map<String, String> databases,
      required String identity, required Future<bool> Function(String) approve,
      Set<String> export = const {}, Set<String> snapshotOnly = const {},
      Set<String> allowIndependentAndroidWrites = const {}}) async {
    if (!kDebugMode) return;
    await unregister();
    final dir = await getApplicationDocumentsDirectory();
    _generation = _nonce();
    _app = app;
    _approve = approve;
    for (final entry in databases.entries) {
      final id = entry.key;
      if (!RegExp(r'^[A-Za-z0-9_][A-Za-z0-9_.-]{0,99}$').hasMatch(id)) throw ArgumentError('Invalid database id');
      final file = File(entry.value);
      if (await FileSystemEntity.type(file.path, followLinks:false) != FileSystemEntityType.file) {
        throw ArgumentError('Database must be an existing regular file');
      }
      final item = <String, dynamic>{'id':id, 'name':file.uri.pathSegments.last,
        'identity':sha256.convert(utf8.encode('$identity/$id')).toString(),
        'live':!snapshotOnly.contains(id), 'size':await file.length()};
      if (Platform.isAndroid && file.parent.path.endsWith('/$app/databases')) {
        item['native'] = file.uri.pathSegments.last;
        item['nativeWrite'] = allowIndependentAndroidWrites.contains(id);
      }
      if (!snapshotOnly.contains(id)) _sources[id] = file.path;
      if (export.contains(id)) {
        final out = File('${dir.path}/janus-$id.sqlite');
        final temp = File('${out.path}.${_nonce()}');
        final db = sqlite3.open(file.path, mode: OpenMode.readOnly);
        try {
          db.execute('VACUUM INTO ?', [temp.path]);
          if (await temp.length() > 67108864) throw StateError('SNAPSHOT_TOO_LARGE');
          item['digest'] = (await sha256.bind(temp.openRead()).first).toString();
          item['size'] = await temp.length();
          item['created'] = DateTime.now().toUtc().toIso8601String();
          await temp.rename(out.path);
        } finally {
          db.close();
          if (await temp.exists()) await temp.delete();
        }
      }
      _entries.add(item);
    }
    if (!_registered) {
      registerExtension('ext.janus.sqlite.rpc', _rpc);
      _registered = true;
    }
    final manifest = File('${dir.path}/janus-sqlite.json');
    final staging = File('${manifest.path}.$_generation');
    await staging.writeAsString(jsonEncode({'version':1, 'engine':'restricted-v1', 'app':app, 'generation':_generation,
      'databases':_entries}), flush:true);
    await staging.rename(manifest.path);
  }

  static Future<ServiceExtensionResponse> _rpc(String method, Map<String,String> args) async {
    ServiceExtensionResponse reply(Map<String,dynamic> data) =>
        ServiceExtensionResponse.result(jsonEncode({...data, 'nonce':args['nonce']}));
    final generation = _generation;
    final id = args['id'] ?? '';
    final path = _sources[id];
    if (!kDebugMode || generation.isEmpty || _busy || path == null ||
        args['generation'] != generation || args['app'] != _app || args['nonce'] == null) {
      return reply({'error':'TARGET_CHANGED'});
    }
    _busy = true;
    try {
      if (args['op'] == 'open') {
        if (_session.isNotEmpty || !await _approve(id).timeout(const Duration(seconds:45)) ||
            generation != _generation) return reply({'error':'ACCESS_DENIED'});
        _session = _nonce();
        _selected = id;
        _sequence = 0;
      } else {
        if (_session.isEmpty || id != _selected || args['session'] != _session ||
            args['seq'] != '${_sequence + 1}') return reply({'error':'SESSION_EXPIRED'});
        _sequence++;
      }
      _timer?.cancel();
      _timer = Timer(const Duration(minutes:15), revoke);
      if (args['op'] == 'open') return reply({'session':_session});
      if (args['op'] == 'close') { revoke(); return reply({}); }
      if (args['op'] != 'query') return reply({'error':'READ_ONLY'});
      final sql = args['sql']!;
      final result = await Isolate.run(() => readSQLite(path, sql));
      if (args['session'] != _session || generation != _generation) return reply({'error':'SESSION_EXPIRED'});
      return reply({'result':result});
    } on SqliteException catch (e) {
      return reply({'error':const {5:'SQLITE_BUSY',6:'SQLITE_LOCKED',9:'QUERY_CANCELLED',
        23:'SQL_NOT_ALLOWED',26:'ENCRYPTED_DB_UNSUPPORTED'}[e.resultCode] ?? 'SQLITE_ERROR'});
    } on ArgumentError {
      return reply({'error':'SQL_EXECUTOR_UNAVAILABLE'});
    } on StateError {
      return reply({'error':'SQL_NOT_ALLOWED'});
    } catch (_) {
      return reply({'error':'BRIDGE_EXECUTION_FAILED'});
    } finally {
      _busy = false;
    }
  }
}
