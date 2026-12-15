import 'dart:math';
import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';
import 'package:janus_sqlite_bridge/janus_sqlite_bridge.dart';
import 'package:sqflite/sqflite.dart';

void main() => runApp(const MaterialApp(home: Demo()));

class Demo extends StatefulWidget {
  const Demo({super.key});
  @override
  State<Demo> createState() => _DemoState();
}

class _DemoState extends State<Demo> {
  late Database inventory;
  late String identity;
  String status = 'Preparing fixtures';
  bool enabled = true;

  @override
  void initState() {
    super.initState();
    prepare();
  }

  Future<void> prepare() async {
    for (final name in ['inventory','catalog']) {
      final db = await openDatabase('${await getDatabasesPath()}/$name.db', version:1,
          onConfigure: (db) async { await db.rawQuery('PRAGMA journal_mode=WAL'); },
          onCreate: (db, version) async {
        await db.execute('CREATE TABLE products(id INTEGER PRIMARY KEY, name TEXT)');
        await db.execute('CREATE INDEX product_name ON products(name)');
        await db.insert('products', {'name':'Sample A'});
        await db.insert('products', {'name':'Sample B'});
        await db.execute('CREATE TABLE instance(id TEXT)');
        await db.insert('instance', {'id':List.generate(16, (_) => Random.secure().nextInt(256)).join('-')});
      });
      if (name == 'inventory') inventory = db;
    }
    identity = (await inventory.query('instance')).first['id'] as String;
    await publish();
  }

  Future<void> publish() async {
    if (kDebugMode) {
      await JanusSQLiteBridge.register(app:'dev.janus.janussqlite',
        databases:{'inventory':inventory.path}, identity:identity,
        // Synthetic sample only. Real applications must prompt their user.
        approve:(id) async => enabled && id == 'inventory',
        export:{'inventory'}, snapshotOnly:enabled ? {} : {'inventory'});
    }
    await updateCount();
  }

  Future<void> updateCount() async {
    final count = Sqflite.firstIntValue(await inventory.rawQuery('SELECT count(*) FROM products'));
    if (mounted) setState(() => status = 'Inventory rows: $count');
  }

  @override
  Widget build(BuildContext context) => Scaffold(
    appBar:AppBar(title:const Text('Janus SQLite')),
    body:Center(child:Column(mainAxisSize:MainAxisSize.min, children:[
      const Text('Synthetic data only'),
      Text(status),
      if (status.startsWith('Inventory')) ...[
        FilledButton(onPressed:() async {
          await inventory.insert('products', {'name':'Sample C'});
          await updateCount();
        }, child:const Text('Add row')),
        OutlinedButton(onPressed:publish, child:const Text('Publish snapshot')),
        OutlinedButton(onPressed:() async {
          enabled = !enabled;
          await publish();
        }, child:Text(enabled ? 'Revoke live access' : 'Enable live access')),
      ],
    ])),
  );
}
