import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/services.dart';

/// Apple and Android return snapshots. The Linux helper streams them instead.
abstract interface class NativeVpnTransport {
  Stream<String> get events;
  bool get pollsStatus;
  bool get supportsMeasurement;
  Future<String?> command(String request);
  Future<String> status();
  void dispose();
}

class PlatformVpnTransport implements NativeVpnTransport {
  const PlatformVpnTransport();

  static const _channel = MethodChannel('autoclash/vpn');

  @override
  Stream<String> get events => const Stream.empty();
  @override
  bool get pollsStatus => true;
  @override
  bool get supportsMeasurement => true;

  @override
  Future<String> command(String request) async =>
      (await _channel.invokeMethod<String>('command', request))!;

  @override
  Future<String> status() async =>
      (await _channel.invokeMethod<String>('status'))!;

  @override
  void dispose() {}
}

class LinuxVpnTransport implements NativeVpnTransport {
  final _events = StreamController<String>();
  Process? _helper;
  Future<Process>? _opening;
  bool _disposed = false;

  @override
  Stream<String> get events => _events.stream;
  @override
  bool get pollsStatus => false;
  @override
  bool get supportsMeasurement => false;
  @override
  Future<String> status() => throw UnsupportedError('Linux streams snapshots');

  Future<Process> _open() async {
    try {
      final path = File(Platform.resolvedExecutable).parent.path;
      final process = await Process.start('$path/autoclash-proxy', const [
        '--tun',
      ]);
      if (_disposed) {
        process.kill();
        throw StateError('VPN transport closed');
      }
      _helper = process;
      unawaited(process.stderr.drain<void>());
      process.stdout
          .transform(utf8.decoder)
          .transform(const LineSplitter())
          .listen(
            (line) {
              if (!_disposed && _helper == process) _events.add(line);
            },
            onError: (Object _) => _lost(process),
            onDone: () => _lost(process),
          );
      return process;
    } finally {
      _opening = null;
    }
  }

  void _lost(Process process) {
    if (_disposed || _helper != process) return;
    _helper = null;
    process.kill();
    _events.addError(StateError('Linux VPN helper unavailable'));
  }

  @override
  Future<String?> command(String request) async {
    final process = _helper ?? await (_opening ??= _open());
    if (!_disposed) {
      process.stdin.writeln(request);
      await process.stdin.flush();
    }
    return null;
  }

  @override
  void dispose() {
    _disposed = true;
    // Closing the socket also releases a pending connection in the service.
    _helper?.kill();
    _helper = null;
    unawaited(_events.close());
  }
}
