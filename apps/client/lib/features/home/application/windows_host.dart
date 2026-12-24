import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/services.dart';

enum ServiceHealth {
  unknown,
  checking,
  ready,
  missing,
  stopped,
  upgrade,
  unavailable,
  installing,
}

class ServiceInfo {
  const ServiceInfo(this.health, {this.version, this.engine});
  final ServiceHealth health;
  final String? version;
  final String? engine;

  factory ServiceInfo.decode(Object? value) {
    if (value is! Map<String, dynamic>) {
      return const ServiceInfo(ServiceHealth.upgrade);
    }
    var health = switch (value['status']) {
      'ready' => ServiceHealth.ready,
      'missing' => ServiceHealth.missing,
      'stopped' => ServiceHealth.stopped,
      'upgrade' => ServiceHealth.upgrade,
      _ => ServiceHealth.unavailable,
    };
    final features = value['features'];
    if (health == ServiceHealth.ready &&
        (value['protocol'] != 2 ||
            features is! List ||
            !features.toSet().containsAll([
              'groups',
              'rule_ack',
              'recovery',
              'delta',
              'source_tasks',
            ]))) {
      health = ServiceHealth.upgrade;
    }
    return ServiceInfo(
      health,
      version: value['version'] as String?,
      engine: value['engine'] as String?,
    );
  }

  String get label => switch (health) {
    ServiceHealth.unknown => '尚未检查',
    ServiceHealth.checking => '正在检查服务',
    ServiceHealth.ready => '已就绪 · 服务 $version · Mihomo $engine',
    ServiceHealth.missing => '尚未安装',
    ServiceHealth.stopped => '服务已停止',
    ServiceHealth.upgrade => '服务协议或版本不兼容，请升级',
    ServiceHealth.unavailable => '无法连接，服务可能被其他窗口占用',
    ServiceHealth.installing => '正在安装并验证服务',
  };
}

abstract interface class WindowsLink {
  Stream<String> get states;
  void send(String json);
  void close();
}

class _ProcessLink implements WindowsLink {
  _ProcessLink(this.process) {
    unawaited(process.stderr.drain<void>());
    unawaited(process.stdin.done.then<void>((_) {}, onError: (Object _) {}));
  }
  final Process process;
  @override
  Stream<String> get states =>
      process.stdout.transform(utf8.decoder).transform(const LineSplitter());
  @override
  void send(String json) => process.stdin.writeln(json);
  @override
  void close() => unawaited(
    process.stdin.close().then<void>((_) {}, onError: (Object _) {}),
  );
}

// The native runner owns the helper handles across Dart engine restarts.
class ResidentLink implements WindowsLink {
  static const _channel = MethodChannel('autoclash/session');
  final _events = StreamController<String>();
  static ResidentLink? _owner;
  static int _serial = 0;
  final String _id = (++_serial).toString();
  static Future<ResidentLink> connect({
    required bool tun,
    bool attach = false,
  }) async {
    final link = ResidentLink();
    _owner = link;
    _channel.setMethodCallHandler((call) async {
      if (link._events.isClosed) return;
      if (call.method == 'frame/${link._id}') {
        link._events.add(call.arguments as String);
      } else if (call.method == 'closed/${link._id}') {
        unawaited(link._events.close());
      }
    });
    try {
      await _channel.invokeMethod<void>(attach ? 'attach' : 'open', [
        tun,
        link._id,
      ]);
      return link;
    } on Object {
      if (_owner == link) {
        _owner = null;
        _channel.setMethodCallHandler(null);
      }
      rethrow;
    }
  }

  @override
  Stream<String> get states => _events.stream;
  @override
  void send(String json) {
    if (_owner != this || _events.isClosed) throw StateError('Session closed');
    unawaited(
      _channel.invokeMethod<void>('send/$_id', json).catchError((Object error) {
        if (!_events.isClosed) _events.addError(error);
      }),
    );
  }

  @override
  void close() {
    if (_owner == this) {
      _owner = null;
      _channel.setMethodCallHandler(null);
      unawaited(
        _channel.invokeMethod<void>('close/$_id').catchError((Object _) {}),
      );
    }
    if (!_events.isClosed) unawaited(_events.close());
  }
}

class WindowsHost {
  const WindowsHost();
  Future<bool> loginStartup([bool? enabled]) async =>
      (await const MethodChannel('autoclash/tray')
          .invokeMethod<bool>('loginStartup', enabled))!;

  String get path =>
      Platform.environment['AUTOCLASH_WINDOWS_HELPER'] ??
      '${File(Platform.resolvedExecutable).parent.path}\\autoclash-proxy.exe';

  Future<WindowsLink> open(bool tun) async {
    if (Platform.isWindows &&
        !Platform.environment.containsKey('AUTOCLASH_WINDOWS_HELPER')) {
      return ResidentLink.connect(tun: tun);
    }
    return _ProcessLink(
      await Process.start(path, tun ? const ['--tun'] : const []),
    );
  }

  Future<WindowsLink> attach(bool tun) =>
      ResidentLink.connect(tun: tun, attach: true);

  Future<Process> openMeasurement() => Process.start(path, const ['--measure']);

  Future<ServiceInfo> check() async {
    final output = await Process.run(path, const [
      '--service-status',
    ], stdoutEncoding: utf8).timeout(const Duration(seconds: 9));
    return ServiceInfo.decode(jsonDecode(output.stdout as String));
  }

  Future<bool> validate(Map<String, Object?> rules) async {
    final process = await Process.start(path, const ['--validate-rules']);
    unawaited(process.stderr.drain<void>());
    final result = process.stdout.transform(utf8.decoder).join();
    process.stdin.writeln(jsonEncode(rules));
    await process.stdin.close();
    return await process.exitCode == 0 && (await result).trim() == 'true';
  }

  // Only a foreground action from settings can request elevation. Do not use
  // a helper override, user-supplied path or shell interpolation for install.
  Future<bool> install() async {
    final base = File(Platform.resolvedExecutable).parent.path;
    final system = Platform.environment['SystemRoot'];
    if (system == null ||
        Platform.environment.containsKey('AUTOCLASH_WINDOWS_HELPER')) {
      return false;
    }
    final output = await Process.run(
      '$system\\System32\\WindowsPowerShell\\v1.0\\powershell.exe',
      [
        '-NoProfile',
        '-NonInteractive',
        '-ExecutionPolicy',
        'RemoteSigned',
        '-File',
        '$base\\install-tun-service.ps1',
      ],
      stdoutEncoding: null,
      stderrEncoding: null,
    );
    return output.exitCode == 0;
  }
}
