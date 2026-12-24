import 'dart:convert';
import 'dart:io';

import 'package:autoclash/features/settings/application/windows_maintenance.dart';
import 'package:flutter_test/flutter_test.dart';

class FakeHost extends MaintenanceHost {
  final calls = <String>[];
  bool configured = true;
  bool valid = true;
  bool published = true;
  @override
  Future<Payload> call(Payload data) async {
    calls.add(data['action'] as String);
    return switch (data['action']) {
      'info' => {
        'status': 'ok',
        'version': '1.0.0',
        'build': 1,
        'configured': configured,
      },
      'check' when !published => {'status': 'unpublished'},
      'check' => {
        'status': 'available',
        'version': '1.1.0',
        'build': 2,
        'ticket': 'signed',
      },
      'download' => {'status': valid ? 'ready' : 'invalid'},
      'install' => {'status': valid ? 'installing' : 'invalid'},
      'export' => {
        'status': 'ok',
        'archive': base64Encode([10, 20, 30]),
      },
      'import' => {
        'status': 'ok',
        'data': {'theme': 'dark'},
      },
      _ => throw StateError('unexpected command'),
    };
  }
}

void main() {
  late WindowsMaintenance service;
  late FakeHost host;
  setUp(() {
    host = FakeHost();
    service = WindowsMaintenance(
      snapshot: () => {'theme': 'dark'},
      restore: (_) async => true,
      automatic: false,
      persist: () {},
      quit: () async => true,
      host: host,
    );
  });
  tearDown(() => service.dispose());
  test('没有更新源时不联网', () async {
    host.configured = false;
    await service.init();
    service.setAutomatic(true);
    await service.check();
    expect(host.calls, ['info']);
    expect(service.phase, UpdatePhase.disabled);
  });
  test('下载完成后才可准备安装，启动前校验失败会阻止退出', () async {
    await service.init();
    await service.check();
    expect(await service.armInstaller(), isFalse);
    await service.download();
    expect(service.ready, isTrue);
    host.valid = false;
    expect(await service.armInstaller(), isFalse);
    expect(service.phase, UpdatePhase.invalid);
  });
  test('签名清单尚未发布时不下载或安装', () async {
    host.published = false;
    await service.init();
    await service.check();
    expect(service.phase, UpdatePhase.unpublished);
    expect(await service.armInstaller(), isFalse);
    expect(host.calls, ['info', 'check']);
  });
  test('自动更新会下载，不直接中断活动会话', () async {
    await service.init();
    service.setAutomatic(true);
    await Future<void>.delayed(Duration.zero);
    expect(host.calls, ['info', 'check', 'download']);
    expect(service.ready, isTrue);
    expect(await service.armInstaller(), isTrue);
  });
  test('备份读写保留原有文件，拒绝超限数据', () async {
    final dir = await Directory.systemTemp.createTemp('autoclash-test-');
    final file = File('${dir.path}/fixture.acbackup');
    addTearDown(() async {
      await file.delete();
      await dir.delete();
    });
    expect(await service.exportFile(file.path, 'fixture password'), isTrue);
    expect(
      (await service.preview(file.path, 'fixture password'))?['theme'],
      'dark',
    );
    await expectLater(
      service.exportFile(file.path, 'fixture password'),
      throwsA(isA<FileSystemException>()),
    );
    expect(await file.readAsBytes(), [10, 20, 30]);
    await file.writeAsBytes(List.filled(301 * 1024, 0));
    expect(await service.preview(file.path, 'fixture password'), isNull);
  });
}
