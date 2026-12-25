import 'dart:convert';
import 'dart:io';

import 'package:autoclash/app/autoclash_app.dart';
import 'package:autoclash/features/home/presentation/nodes_page.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  const mac = MethodChannel('autoclash/mac');
  const vpn = MethodChannel('autoclash/vpn');
  final messenger =
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;

  testWidgets('macOS restores settings and waits for a menu action by default', (
    tester,
  ) async {
    final commands = <Map<String, dynamic>>[];
    final phases = <String>[];
    final saves = <Map<String, dynamic>>[];
    messenger.setMockMethodCallHandler(mac, (call) async {
      switch (call.method) {
        case 'readPreferences':
          return jsonEncode({
            'theme': 'light',
            'sources': [
              {
                'id': 'manual-unit',
                'url': 'https://test.invalid/sample',
                'enabled': true,
              },
            ],
          });
        case 'writePreferences':
          saves.add(jsonDecode(call.arguments as String) as Map<String, dynamic>);
          return true;
        case 'state':
          phases.add(call.arguments as String);
      }
      return null;
    });
    messenger.setMockMethodCallHandler(vpn, (call) async {
      if (call.method == 'status') return '{"state":"stopped"}';
      final request = jsonDecode(call.arguments as String) as Map<String, dynamic>;
      commands.add(request);
      if (request['action'] == 'start') {
        return '{"state":"direct","tunnel":true}';
      }
      return '{"state":"stopped"}';
    });
    addTearDown(() {
      messenger.setMockMethodCallHandler(mac, null);
      messenger.setMockMethodCallHandler(vpn, null);
    });
    Future<void> fromMenu(String name) async {
      await messenger.handlePlatformMessage(
        mac.name,
        const StandardMethodCodec().encodeMethodCall(MethodCall(name)),
        (_) {},
      );
      await tester.pumpAndSettle();
    }

    await tester.pumpWidget(const AutoClashApp());
    await tester.pumpAndSettle();
    expect(commands, isEmpty);
    expect(phases.last, 'stopped');
    await tester.tap(find.byTooltip('切换明暗主题'));
    await tester.pumpAndSettle();
    expect(saves.last['theme'], 'dark');
    expect((saves.last['sources'] as List).single['id'], 'manual-unit');
    await fromMenu('toggle');
    expect(commands.single['action'], 'start');
    expect((commands.single['sources'] as List).single['id'], 'manual-unit');
    expect(phases.last, 'noNodes');
    await fromMenu('toggle');
    expect(commands.last['action'], 'stop');
    expect(phases.last, 'stopped');
    await fromMenu('nodes');
    expect(find.byType(NodesPage), findsOneWidget);
    await tester.pumpWidget(const SizedBox());
  }, skip: !Platform.isMacOS);

  testWidgets('macOS protects unreadable settings', (tester) async {
    final writes = <String>[];
    messenger.setMockMethodCallHandler(mac, (call) async {
      if (call.method == 'writePreferences') writes.add(call.method);
      return null;
    });
    messenger.setMockMethodCallHandler(vpn, (_) async => '{"state":"stopped"}');
    addTearDown(() {
      messenger.setMockMethodCallHandler(mac, null);
      messenger.setMockMethodCallHandler(vpn, null);
    });
    await tester.pumpWidget(const AutoClashApp());
    await tester.pumpAndSettle();
    await tester.tap(find.byTooltip('切换明暗主题'));
    await tester.pumpAndSettle();
    await tester.pumpWidget(const SizedBox());
    expect(writes, isEmpty);
  }, skip: !Platform.isMacOS);

  testWidgets('macOS opt-in startup and profile removal', (tester) async {
    final commands = <String>[];
    final saves = <Map<String, dynamic>>[];
    var login = false;
    var connected = false;
    messenger.setMockMethodCallHandler(mac, (call) async {
      switch (call.method) {
        case 'readPreferences':
          return '{"auto_connect":true}';
        case 'loginItem':
          login = call.arguments as bool? ?? login;
          return login ? 'on' : 'off';
        case 'writePreferences':
          saves.add(jsonDecode(call.arguments as String) as Map<String, dynamic>);
          return true;
      }
      return null;
    });
    messenger.setMockMethodCallHandler(vpn, (call) async {
      if (call.method == 'command') {
        final request = jsonDecode(call.arguments as String) as Map;
        final action = request['action'] as String;
        commands.add(action);
        connected = action == 'start';
      }
      return connected ? '{"state":"direct","tunnel":true}' : '{"state":"stopped"}';
    });
    addTearDown(() {
      messenger.setMockMethodCallHandler(mac, null);
      messenger.setMockMethodCallHandler(vpn, null);
    });
    await tester.pumpWidget(const AutoClashApp());
    await tester.pumpAndSettle();
    expect(commands, ['start']);

    // Reopening the window must attach to the running extension.
    await tester.pumpWidget(const SizedBox());
    await tester.pumpWidget(const AutoClashApp());
    await tester.pumpAndSettle();
    expect(commands, ['start']);
    await tester.tap(find.byTooltip('设置'));
    await tester.pumpAndSettle();
    Future<void> tap(String text) async {
      final item = find.text(text);
      await tester.ensureVisible(item);
      await tester.pumpAndSettle();
      await tester.tap(item);
      await tester.pumpAndSettle();
    }

    await tap('登录时启动');
    expect(login, isTrue);
    await tap('静默启动');
    expect(saves.last['silent_start'], isTrue);
    await tap('移除 VPN 配置');
    await tap('取消');
    expect(commands, ['start']);
    await tap('移除 VPN 配置');
    await tap('移除');
    expect(commands, ['start', 'revoke']);
    expect(saves.last['auto_connect'], isFalse);
    await tester.pumpWidget(const SizedBox());
  }, skip: !Platform.isMacOS);
}
