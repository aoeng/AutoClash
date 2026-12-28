import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:autoclash/app/app_theme.dart';
import 'package:autoclash/features/home/application/native_vpn_controller.dart';
import 'package:autoclash/features/home/application/native_vpn_transport.dart';
import 'package:autoclash/features/home/domain/vpn_snapshot.dart';
import 'package:autoclash/features/home/presentation/home_page.dart';
import 'package:autoclash/features/home/presentation/nodes_page.dart';
import 'package:autoclash/features/rules/application/rules_controller.dart';
import 'package:autoclash/features/subscriptions/application/subscriptions_controller.dart';
import 'package:autoclash/features/subscriptions/domain/subscription_source.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

class _Host implements NativeVpnTransport {
  final messages = StreamController<String>.broadcast(sync: true);
  final sent = <Map<String, dynamic>>[];
  final pending = <Completer<String?>>[];
  bool deferred = false;
  @override
  bool pollsStatus = false;
  @override
  bool supportsMeasurement = true;
  String current = '{"state":"stopped"}';
  @override
  Stream<String> get events => messages.stream;
  @override
  Future<String> status() async => current;
  @override
  Future<String?> command(String request) async {
    sent.add(jsonDecode(request) as Map<String, dynamic>);
    if (!deferred) return null;
    final reply = Completer<String?>();
    pending.add(reply);
    return reply.future;
  }

  @override
  void dispose() {
    unawaited(messages.close());
  }
}

const node = {'id': 'sample', 'name': 'Node', 'latency_ms': 24};
String running({bool manual = false}) => jsonEncode({
  'state': 'running',
  'tunnel': true,
  'node': node,
  'nodes': [node],
  'manual': manual,
});

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  late _Host host;
  late PreviewSubscriptionsController sources;
  late PreviewRulesController rules;
  late NativeVpnController controller;

  setUp(() {
    host = _Host();
    sources = PreviewSubscriptionsController(initialSources: const []);
    rules = PreviewRulesController();
    controller = NativeVpnController(
      host: host,
      subscriptions: sources,
      rules: rules,
    );
  });
  tearDown(() {
    controller.dispose();
    sources.dispose();
    rules.dispose();
  });

  test('实时测速保留已浏览的所有页，未通过的节点不能选为出口', () async {
    host.deferred = true;
    final state = {
      'state': 'direct',
      'tunnel': true,
      'measuring': true,
      'node_count': 2,
      'progress': {'stage': 'https', 'completed': 0, 'total': 2},
      'nodes_version': 'v1',
    };
    host.messages.add(jsonEncode(state));
    void reply(int index, String status) {
      host.pending.last.complete(
        jsonEncode({
          ...state,
          'offset': index,
          'nodes': [
            {...node, 'id': 'n$index', 'probe_status': status},
          ],
        }),
      );
    }

    for (var i = 0; i < 2; i++) {
      final task = controller.loadNextPage();
      reply(i, 'queued');
      await task;
    }
    final before = controller.snapshot.nodes;
    expect(before, hasLength(2));
    controller.selectNode(before.first);
    expect(host.sent.where((e) => e['action'] == 'select'), isEmpty);
    state['nodes_version'] = 'v2';
    host.messages.add(jsonEncode(state));
    expect(controller.snapshot.nodes, same(before));
    final task = controller.loadNextPage();
    reply(0, 'testing');
    await Future<void>.delayed(Duration.zero);
    expect(controller.snapshot.nodes, same(before));
    expect(host.sent.last['offset'], 1);
    reply(1, 'failed');
    await task;
    expect(controller.snapshot.nodes.map((n) => n.probeStatus), [
      'testing',
      'failed',
    ]);
    expect(controller.hasMoreNodes, isFalse);
  });

  test('状态按版本复用，分页只在请求时加载，迟到页不跨轮次', () async {
    host.deferred = true;
    final state = {
      'state': 'running',
      'tunnel': true,
      'node': node,
      'node_count': 2,
      'nodes_version': 'v1',
    };
    host.messages.add(jsonEncode(state));
    expect(controller.nodeCount, 2);
    expect(host.sent, isEmpty);
    final first = controller.loadNextPage();
    expect(host.sent.single['action'], 'nodes');
    host.pending.first.complete(
      jsonEncode({
        ...state,
        'offset': 0,
        'nodes': [node],
      }),
    );
    await first;
    int changes = 0;
    controller.addListener(() => changes++);
    host.messages.add(jsonEncode(state));
    expect(changes, 0);
    expect(controller.snapshot.nodes.single.id, 'sample');
    final second = controller.loadNextPage();
    expect(host.sent.last['offset'], 1);
    host.messages.add(jsonEncode({...state, 'nodes_version': 'v2'}));
    host.pending.last.complete(
      jsonEncode({
        ...state,
        'offset': 1,
        'nodes': [node],
      }),
    );
    await second;
    expect(controller.snapshot.nodes, isEmpty);
  });

  test(
    'bundled public catalog matches the release input and starts disabled',
    () async {
      final bundled = await rootBundle.loadString('assets/source-catalog.json');
      final original = File('../../data/sources/catalog.json')
          .readAsStringSync();
      expect(jsonDecode(bundled), jsonDecode(original));
      final items = readCatalog(bundled);
      expect(items, hasLength(3));
      final restored = readCatalog(
        bundled,
        enabledIds: const {
          'pawdroid-free-servers-sub',
          'leon406-subcrawler-vless',
        },
      );
      expect(restored.where((item) => item.enabled).map((item) => item.id), [
        'pawdroid-free-servers-sub',
      ]);
      expect(
        items.every(
          (item) =>
              !item.enabled && item.subscriptionUrl.startsWith('https://'),
        ),
        isTrue,
      );
    },
  );

  test('no running state before tunnel confirmation, no stale selection on direct or stop', () {
    controller.toggle();
    expect(host.sent.single['sources'], isEmpty);
    expect(host.sent.single['rules'], isNotEmpty);
    expect(controller.snapshot.phase, VpnPhase.connecting);
    for (final phase in ['direct', 'running']) {
      host.messages.add('{"state":"$phase","tunnel":false}');
      expect(controller.snapshot.phase, VpnPhase.failed);
    }
    host.messages.add(running());
    expect(controller.snapshot.node?.id, 'sample');
    controller.selectNode(controller.snapshot.node!);
    expect(host.sent.last['node_id'], 'sample');
    expect(
      controller.snapshot.node?.selectionKind,
      NodeSelectionKind.automatic,
    );
    host.messages.add(running(manual: true));
    expect(controller.snapshot.node?.selectionKind, NodeSelectionKind.manual);
    controller.selectAutomatically();
    expect(host.sent.last['action'], 'auto');
    host.messages.add('{"state":"direct","tunnel":true}');
    expect(controller.snapshot.phase, VpnPhase.noNodes);
    expect(controller.snapshot.node, isNull);
    controller.toggle();
    host.messages.add('{"state":"stopped"}');
    expect(controller.snapshot.phase, VpnPhase.stopped);
  });

  test(
    'source changes require stop acknowledgement and discard late snapshots',
    () {
      sources.addManualSource('https://example.org/a');
      final id = sources.sources.single.id;
      controller.toggle();
      expect((host.sent.single['sources'] as List).single['id'], id);
      host.messages.add(running());
      sources.setEnabled(id, false);
      expect(host.sent.last['action'], 'stop');
      sources.updateManualSource(id, 'https://example.org/b');
      host.messages.add(running());
      expect(controller.snapshot.phase, VpnPhase.connecting);
      expect(controller.snapshot.node, isNull);
      host.messages.add('{"state":"stopped"}');
      expect(host.sent.last['action'], 'start');
      expect(host.sent.last['sources'], isEmpty);
      host.messages.add('{"state":"direct","tunnel":true}');
      sources.updateManualSource(id, 'https://example.org/c');
      expect(host.sent, hasLength(3));
    },
  );

  test('rule edits made during startup are applied when ready', () {
    controller.toggle();
    rules.addUserRule('example.org');
    expect(host.sent, hasLength(1));
    host.messages.add('{"state":"direct","tunnel":true}');
    expect(host.sent.last['action'], 'rules');
    expect((host.sent.last['rules'] as List).first['domain'], 'example.org');
    expect(host.sent.last.containsKey('sources'), isFalse);
  });

  test('measurement can be canceled independently of the tunnel', () {
    controller.toggleMeasurement();
    expect(host.sent, isEmpty);
    host.messages.add('{"state":"direct","tunnel":true,"measuring":true}');
    controller.toggleMeasurement();
    expect(host.sent.single['action'], 'cancel');
    host.messages.add('{"state":"direct","tunnel":true}');
    controller.toggleMeasurement();
    expect(host.sent.last['action'], 'initialize');
    expect(controller.snapshot.phase, VpnPhase.noNodes);
    host.supportsMeasurement = false;
    expect(controller.canMeasure, isFalse);
  });

  test('late permission grant cannot undo a newer stop', () async {
    host.deferred = true;
    controller.toggle();
    controller.toggle();
    expect(host.sent.last['action'], 'stop');
    host.pending.last.complete('{"state":"stopped"}');
    await Future<void>.delayed(Duration.zero);
    host.pending.first.complete(running());
    await Future<void>.delayed(Duration.zero);
    expect(controller.snapshot.phase, VpnPhase.stopped);
  });

  test('channel error does not expose native exception content', () async {
    host.deferred = true;
    controller.toggle();
    host.pending.single.completeError(StateError('private'));
    await Future<void>.delayed(Duration.zero);
    expect(controller.snapshot.phase, VpnPhase.failed);
    expect(controller.snapshot.message, isNot(contains('private')));
  });

  testWidgets('原生节点按地区和延迟筛选，选择仍使用节点 ID', (tester) async {
    host.messages.add(
      jsonEncode({
        'state': 'running',
        'tunnel': true,
        'node': node,
        'nodes': [
          node,
          {'id': 'b', 'name': 'Second', 'country': 'Japan', 'latency_ms': 160},
        ],
      }),
    );
    await tester.pumpWidget(
      MaterialApp(
        theme: buildLightTheme(),
        home: NodesPage(controller: controller),
      ),
    );
    await tester.enterText(find.byType(TextField), 'japan');
    await tester.pumpAndSettle();
    expect(find.text('Node'), findsNothing);
    expect(find.text('Second'), findsOneWidget);
    await tester.tap(find.text('≤ 100 ms'));
    await tester.pumpAndSettle();
    expect(find.text('Second'), findsNothing);
    await tester.tap(find.text('≤ 100 ms'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Second'));
    await tester.pump();
    expect(host.sent.last, {'action': 'select', 'node_id': 'b'});
    await tester.pumpWidget(const SizedBox());
  });

  testWidgets('窄屏原生节点空状态直达订阅，不发起 VPN 连接', (tester) async {
    tester.view.devicePixelRatio = 1;
    tester.view.physicalSize = const Size(375, 760);
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);
    await tester.pumpWidget(
      MaterialApp(
        theme: buildLightTheme(),
        home: HomePage(
          controller: controller,
          rules: rules,
          subscriptions: sources,
          themeMode: ThemeMode.light,
          onThemeModeChanged: (_) {},
        ),
      ),
    );
    await tester.tap(find.text('节点'));
    await tester.pumpAndSettle();
    expect(find.text('未启用订阅'), findsOneWidget);
    await tester.tap(find.text('管理订阅'));
    await tester.pumpAndSettle();
    expect(find.text('添加'), findsOneWidget);
    expect(sources.sources, isEmpty);
    expect(host.sent, isEmpty);
    await tester.pumpWidget(const SizedBox());
  });

  testWidgets('native switch and channel restore, poll, and stop', (
    tester,
  ) async {
    final messenger =
        TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
    const channel = MethodChannel('autoclash/vpn');
    final calls = <String>[];
    var ready = false;
    messenger.setMockMethodCallHandler(channel, (call) async {
      calls.add(call.method);
      if (call.method == 'status') {
        expect(call.arguments, isNull);
        return ready ? running() : '{"state":"stopped"}';
      }
      final input = jsonDecode(call.arguments as String);
      return input['action'] == 'stop'
          ? '{"state":"stopped"}'
          : '{"state":"connecting"}';
    });
    addTearDown(() => messenger.setMockMethodCallHandler(channel, null));
    final native = NativeVpnController(
      host: const PlatformVpnTransport(),
      subscriptions: sources,
      rules: rules,
    );
    addTearDown(native.dispose);
    await tester.pumpWidget(
      MaterialApp(
        theme: buildLightTheme(),
        home: HomePage(
          controller: native,
          themeMode: ThemeMode.light,
          onThemeModeChanged: (_) {},
        ),
      ),
    );
    await tester.pump();
    expect(find.text('VPN 已关闭'), findsOneWidget);
    await tester.tap(find.byTooltip('启用 TUN'));
    await tester.pump();
    expect(find.text('正在连接'), findsOneWidget);
    ready = true;
    await tester.pump(const Duration(milliseconds: 1600));
    await tester.pump();
    expect(find.text('VPN 已开启'), findsOneWidget);
    await tester.tap(find.byTooltip('停用 TUN'));
    await tester.pump();
    expect(find.text('VPN 已关闭'), findsOneWidget);
    expect(calls, ['status', 'command', 'status', 'command']);
  });
}
