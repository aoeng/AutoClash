import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../../home/application/windows_host.dart';

typedef Payload = Map<String, dynamic>;

class MaintenanceScope extends InheritedNotifier<WindowsMaintenance> {
  const MaintenanceScope({
    required WindowsMaintenance controller,
    required super.child,
    super.key,
  }) : super(notifier: controller);
  static WindowsMaintenance? of(BuildContext context) =>
      context.dependOnInheritedWidgetOfExactType<MaintenanceScope>()?.notifier;
}

class MaintenanceHost {
  const MaintenanceHost();
  Future<String?> choose(bool save) =>
      const MethodChannel('autoclash/tray')
          .invokeMethod<String>(save ? 'exportBackup' : 'importBackup');
  Future<Payload> call(Payload data) async {
    final installing = data['action'] == 'install';
    if (installing &&
        Platform.environment.containsKey('AUTOCLASH_WINDOWS_HELPER')) {
      throw const FormatException();
    }
    final process = await Process.start(
      const WindowsHost().path,
      ['--maintenance'],
      mode: installing
          ? ProcessStartMode.detachedWithStdio
          : ProcessStartMode.normal,
    );
    unawaited(process.stderr.drain<void>());
    final line = process.stdout
        .transform(utf8.decoder)
        .transform(const LineSplitter())
        .first;
    process.stdin.writeln(jsonEncode(data));
    await process.stdin.close();
    return jsonDecode(await line.timeout(const Duration(minutes: 5)))
        as Payload;
  }
}

enum UpdatePhase {
  loading,
  disabled,
  idle,
  checking,
  unpublished,
  current,
  available,
  downloading,
  ready,
  invalid,
  network,
  installing,
}

class WindowsMaintenance extends ChangeNotifier {
  WindowsMaintenance({
    required this.snapshot,
    required this.restore,
    required this.automatic,
    required this.persist,
    required this.quit,
    this.host = const MaintenanceHost(),
    this.schedule,
  });
  final Future<void> Function(bool)? schedule;
  final Payload Function() snapshot;
  final Future<bool> Function(Payload) restore;
  final Future<bool> Function() quit;
  final VoidCallback persist;
  final MaintenanceHost host;
  Timer? _daily;
  bool _disposed = false;
  bool automatic;
  UpdatePhase phase = UpdatePhase.loading;
  String version = '—';
  String? next;
  String? _ticket;
  bool get busy => const [
    UpdatePhase.loading,
    UpdatePhase.checking,
    UpdatePhase.downloading,
    UpdatePhase.installing,
  ].contains(phase);
  bool get ready => phase == UpdatePhase.ready;
  bool configured = false;
  String get label => switch (phase) {
    UpdatePhase.loading => '正在读取版本',
    UpdatePhase.disabled => '此构建未配置签名更新源',
    UpdatePhase.idle => '可检查签名更新',
    UpdatePhase.checking => '正在检查更新',
    UpdatePhase.unpublished => '暂未找到稳定版更新清单',
    UpdatePhase.current => '已是最新版本',
    UpdatePhase.available => '发现新版本 $next',
    UpdatePhase.downloading => '正在下载并校验 $next',
    UpdatePhase.ready => '已验证 $next，可退出安装',
    UpdatePhase.invalid => '签名、有效期或文件校验失败，已拒绝更新',
    UpdatePhase.network => '检查或下载失败，请稍后重试',
    UpdatePhase.installing => '正在准备退出安装',
  };
  void _set(UpdatePhase value) {
    phase = value;
    if (!_disposed) notifyListeners();
  }

  Future<void> init({bool checkOnStart = true}) async {
    try {
      final info = await host.call({'action': 'info'});
      if (_disposed) return;
      if (info['status'] != 'ok') throw const FormatException();
      version = '${info['version']} (${info['build']})';
      configured = info['configured'] == true;
      _set(configured ? UpdatePhase.idle : UpdatePhase.disabled);
      if (configured) {
        await _schedule();
        if (checkOnStart) _auto();
      }
    } on Object {
      _set(UpdatePhase.network);
    }
  }

  Future<void> _schedule() async {
    _daily?.cancel();
    if (schedule != null) {
      try {
        await schedule!(automatic);
        return;
      } on Object {
        // Hosts without a native timer use the foreground timer.
      }
    }
    if (!_disposed && automatic) {
      _daily = Timer.periodic(const Duration(days: 1), (_) => _auto());
    }
  }

  void _auto() {
    if (automatic && !_disposed && !busy) unawaited(check());
  }

  void setAutomatic(bool enabled) {
    if (!configured || busy) return;
    automatic = enabled;
    unawaited(_schedule());
    persist();
    notifyListeners();
    _auto();
  }

  Future<void> check() async {
    if (!configured || busy || _disposed) return;
    _set(UpdatePhase.checking);
    _ticket = null;
    try {
      final result = await host.call({'action': 'check'});
      if (_disposed) return;
      switch (result['status']) {
        case 'unpublished':
          _set(UpdatePhase.unpublished);
        case 'current':
          _set(UpdatePhase.current);
        case 'available':
          _ticket = result['ticket'] as String;
          next = '${result['version']} (${result['build']})';
          _set(UpdatePhase.available);
          if (automatic) await download();
        case 'invalid':
          _set(UpdatePhase.invalid);
        default:
          _set(UpdatePhase.network);
      }
    } on Object {
      _set(UpdatePhase.network);
    }
  }

  Future<void> download() async {
    if (_disposed || phase != UpdatePhase.available) return;
    _set(UpdatePhase.downloading);
    try {
      final result = await host.call({'action': 'download', 'ticket': _ticket});
      _set(switch (result['status']) {
        'ready' => UpdatePhase.ready,
        'invalid' => UpdatePhase.invalid,
        _ => UpdatePhase.network,
      });
    } on Object {
      _set(UpdatePhase.network);
    }
  }

  Future<bool> armInstaller() async {
    if (!ready || _disposed) return false;
    _set(UpdatePhase.installing);
    try {
      final result = await host.call({'action': 'install', 'ticket': _ticket});
      if (result['status'] == 'installing') return true;
    } on Object {
      /* The app stays open when the helper cannot confirm. */
    }
    _set(UpdatePhase.invalid);
    return false;
  }

  Future<bool> exportFile(String path, String pass) async {
    final reply = await host.call({
      'action': 'export',
      'data': snapshot(),
      'password': pass,
    });
    if (reply['status'] != 'ok') return false;
    final bytes = base64Decode(reply['archive'] as String);
    final file = File(path);
    await file.create(exclusive: true);
    try {
      await file.writeAsBytes(bytes, flush: true);
    } on Object {
      await file.delete();
      rethrow;
    }
    return true;
  }

  Future<Payload?> preview(String path, String pass) async {
    final file = File(path);
    if (await file.length() > 300 * 1024) return null;
    final data = await file
        .openRead(0, 300 * 1024 + 1)
        .fold<List<int>>([], (all, chunk) => all..addAll(chunk));
    if (data.length > 300 * 1024) return null;
    final reply = await host.call({
      'action': 'import',
      'password': pass,
      'archive': base64Encode(data),
    });
    return reply['status'] == 'ok' ? reply['data'] as Payload : null;
  }

  @override
  void dispose() {
    _disposed = true;
    _daily?.cancel();
    super.dispose();
  }
}
