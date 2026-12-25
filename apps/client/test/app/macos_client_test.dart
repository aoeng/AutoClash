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

  testWidgets('macOS restores settings, routes status actions and never auto-connects', (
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
      if (request['action'] == 'start') return '{"state":"direct","tunnel":true}';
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

  testWidgets('macOS unreadable settings never overwrite the keychain', (tester) async {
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
}
