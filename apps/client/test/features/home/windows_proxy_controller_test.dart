import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'dart:ui' as ui;

import 'package:autoclash/app/app_theme.dart';
import 'package:autoclash/features/home/application/windows_host.dart';
import 'package:autoclash/features/home/application/windows_proxy_controller.dart';
import 'package:autoclash/features/home/domain/vpn_snapshot.dart';
import 'package:autoclash/features/home/presentation/home_page.dart';
import 'package:autoclash/features/home/presentation/nodes_page.dart';
import 'package:autoclash/features/home/presentation/widgets/current_node_card.dart';
import 'package:autoclash/features/home/presentation/widgets/home_top_bar.dart';
import 'package:autoclash/features/rules/application/rules_controller.dart';
import 'package:autoclash/features/settings/presentation/settings_page.dart';
import 'package:autoclash/features/subscriptions/application/subscriptions_controller.dart';
import 'package:autoclash/features/subscriptions/presentation/subscriptions_page.dart';
import 'package:flutter/rendering.dart' show RenderRepaintBoundary;
import 'package:flutter/services.dart' show FontLoader;
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

const ready = {
  'state': 'stopped',
  'service': {
    'status': 'ready',
    'protocol': 2,
    'version': '2.5',
    'engine': 'v1.19.34',
    'features': ['groups', 'rule_ack', 'recovery', 'delta', 'source_tasks'],
  },
};
const active = {'state': 'direct', 'tunnel': true, 'grouped': true};

class _Link implements WindowsLink {
  final events = StreamController<String>.broadcast(sync: true);
  final sent = <Map<String, dynamic>>[];
  bool closed = false;
  @override
  Stream<String> get states => events.stream;
  @override
  void send(String json) => sent.add(jsonDecode(json) as Map<String, dynamic>);
  @override
  void close() {
    closed = true;
  }

  void emit(Map<String, Object> event) => events.add(jsonEncode(event));
  void ack(int revision, bool applied) => emit({
    ...active,
    'rule_ack': {'revision': revision, 'applied': applied},
  });
}

class _Host extends WindowsHost {
  final links = <_Link>[];
  _Link get link => links.last;
  bool valid = true;
  bool installed = false;
  bool login = false;
  bool? lastTun;
  bool failLogin = false;
  int measurements = 0;

  @override
  Future<Never> openMeasurement() async {
    measurements++;
    throw StateError('No helper in widget tests');
  }

  @override
  Future<bool> loginStartup([bool? enabled]) async {
    if (failLogin) throw StateError('unavailable');
    return login = enabled ?? login;
  }

  Completer<void>? opening;
  @override
  Future<WindowsLink> attach(bool tun) => open(tun);

  @override
  Future<WindowsLink> open(bool tun) async {
    lastTun = tun;
    final next = _Link();
    links.add(next);
    await opening?.future;
    return next;
  }

  @override
  Future<bool> validate(Map<String, Object?> rules) async => valid;
  @override
  Future<ServiceInfo> check() async =>
      ServiceInfo(installed ? ServiceHealth.ready : ServiceHealth.upgrade);
  @override
  Future<bool> install() async => installed = true;
}

void main() {
  late _Host host;
  late PreviewRulesController rules;
  late PreviewSubscriptionsController subscriptions;
  late WindowsProxyController controller;
  int saves = 0, errors = 0;
  void setup({
    bool autoConnect = false,
    bool silentStart = false,
    bool useTun = true,
  }) {
    saves = errors = 0;
    host = _Host();
    rules = PreviewRulesController(initialRules: []);
    subscriptions = PreviewSubscriptionsController(initialSources: []);
    controller = WindowsProxyController(
      rules: rules,
      subscriptions: subscriptions,
      host: host,
      autoConnect: autoConnect,
      silentStart: silentStart,
      useTun: useTun,
      onPreferencesChanged: () => saves++,
      onRuleFailure: () => errors++,
    );
  }

  void finish() {
    controller.dispose();
    rules.dispose();
    subscriptions.dispose();
  }

  Future<void> start(WidgetTester tester) async {
    controller.toggle();
    await tester.pump();
    expect(host.link.sent, isEmpty);
    host.link.emit(ready);
    expect(host.link.sent.single['action'], 'start');
    host.link.emit(active);
    expect(controller.snapshot.phase, VpnPhase.noNodes);
  }

  Future<void> home(WidgetTester tester) async {
    await tester.pumpWidget(
      MaterialApp(
        theme: buildLightTheme(),
        home: HomePage(
          controller: controller,
          windowsProxy: controller,
          subscriptions: subscriptions,
          themeMode: ThemeMode.light,
          onThemeModeChanged: (_) {},
        ),
      ),
    );
    expect(
      find.descendant(
        of: find.byType(CurrentNodeCard),
        matching: find.text('设置'),
      ),
      findsNothing,
    );
  }

  testWidgets('桌面和窄屏复用主导航，未启用订阅时可从节点页直接管理订阅', (tester) async {
    setup();
    final output = Platform.environment['AUTOCLASH_UI_REPORT'];
    final boundary = GlobalKey();
    if (output != null) {
      await tester.runAsync(() async {
        final text = await File(Platform.environment['AUTOCLASH_CJK_FONT']!)
            .readAsBytes();
        final icons = await File(
          '${Platform.environment['FLUTTER_ROOT']}/bin/cache/artifacts/'
          'material_fonts/MaterialIcons-Regular.otf',
        ).readAsBytes();
        for (final font in ['Segoe UI', 'monospace', 'MaterialIcons']) {
          final bytes = font == 'MaterialIcons' ? icons : text;
          final loader = FontLoader(font);
          loader.addFont(Future.value(bytes.buffer.asByteData()));
          await loader.load();
        }
      });
    }
    Future<void> capture(String name) async {
      if (output == null) return;
      await tester.pumpAndSettle();
      final view =
          boundary.currentContext!.findRenderObject() as RenderRepaintBoundary;
      await tester.runAsync(() async {
        final image = await view.toImage();
        try {
          final png = await image.toByteData(format: ui.ImageByteFormat.png);
          await File('$output/$name.png')
              .writeAsBytes(png!.buffer.asUint8List());
        } finally {
          image.dispose();
        }
      });
    }

    tester.view.devicePixelRatio = 1;
    tester.view.physicalSize = const Size(1120, 740);
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);
    var theme = ThemeMode.dark;
    await tester.pumpWidget(
      StatefulBuilder(
        builder: (context, update) => RepaintBoundary(
          key: boundary,
          child: MaterialApp(
            debugShowCheckedModeBanner: false,
            theme: buildLightTheme(),
            darkTheme: buildDarkTheme(),
            themeMode: theme,
            home: HomePage(
              controller: controller,
              windowsProxy: controller,
              subscriptions: subscriptions,
              rules: rules,
              themeMode: theme,
              onThemeModeChanged: (value) => update(() => theme = value),
            ),
          ),
        ),
      ),
    );
    expect(find.text('网络异常'), findsNothing);
    expect(find.textContaining('点击开关'), findsNothing);
    expect(tester.getCenter(find.text('订阅')).dy, lessThan(72));
    await capture('01-home-dark');
    await tester.tap(find.byTooltip('切换明暗主题'));
    await tester.pumpAndSettle();
    expect(theme, ThemeMode.light);
    await capture('02-home-light');
    await tester.tap(find.text('节点'));
    await tester.pumpAndSettle();
    await capture('03-nodes');
    await tester.tap(find.text('管理订阅'));
    await tester.pumpAndSettle();
    expect(find.byType(SubscriptionsPage), findsOneWidget);
    await capture('04-subscriptions');
    tester.view.physicalSize = const Size(320, 680);
    await tester.pumpAndSettle();
    expect(tester.getCenter(find.text('规则')).dy, greaterThan(600));
    await capture('09-subscriptions-narrow');
    await tester.tap(find.text('首页'));
    await tester.pumpAndSettle();
    expect(find.byType(CurrentNodeCard), findsOneWidget);
    await capture('07-home-narrow');
    await tester.tap(find.text('节点'));
    await tester.pumpAndSettle();
    expect(find.text('管理订阅'), findsOneWidget);
    await capture('08-nodes-narrow');
    await tester.tap(find.text('规则'));
    await tester.pumpAndSettle();
    expect(find.text('命中预览'), findsOneWidget);
    expect(
      tester.getCenter(find.byTooltip('管理规则')).dy,
      lessThan(tester.getCenter(find.text('域名或 IP')).dy),
    );
    await capture('05-rules-narrow');
    tester.platformDispatcher.textScaleFactorTestValue = 1.4;
    addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
    await tester.pumpAndSettle();
    expect(find.byTooltip('命中预览'), findsOneWidget);
    expect(find.byTooltip('管理规则'), findsOneWidget);
    await capture('10-rules-large-text');
    tester.platformDispatcher.clearTextScaleFactorTestValue();
    await tester.pumpAndSettle();
    await tester.tap(find.byTooltip('设置'));
    await tester.pumpAndSettle();
    expect(find.text('Windows TUN 服务'), findsOneWidget);
    expect(find.text('升级'), findsOneWidget);
    expect(find.text('需要升级'), findsOneWidget);
    expect(find.byTooltip('服务协议或版本不兼容，请升级'), findsOneWidget);
    await capture('06-settings-narrow');
    await tester.binding.handlePopRoute();
    await tester.pumpAndSettle();
    expect(find.byType(CurrentNodeCard), findsOneWidget);
    expect(host.links, isEmpty);
    await tester.pumpWidget(const SizedBox());
    finish();
  });

  testWidgets('启动开关相互独立，写入失败保留原状态，设置不会立即连接', (tester) async {
    setup();
    controller.startOnLaunch();
    expect(host.links, isEmpty);
    await tester.pumpWidget(
      MaterialApp(
        theme: buildDarkTheme(),
        home: SettingsPage(
          themeMode: ThemeMode.dark,
          onThemeModeChanged: (_) {},
          windowsProxy: controller,
        ),
      ),
    );
    await tester.pumpAndSettle();
    final settingsList = find
        .descendant(
          of: find.byType(ListView),
          matching: find.byType(Scrollable),
        )
        .first;
    for (final label in ['开机启动', '静默启动', '启动时自动连接']) {
      final tile = find.widgetWithText(SwitchListTile, label);
      await tester.scrollUntilVisible(tile, 160, scrollable: settingsList);
      await tester.pumpAndSettle();
      expect(tester.widget<SwitchListTile>(tile).value, isFalse);
      await tester.tap(tile);
      await tester.pumpAndSettle();
      expect(tester.widget<SwitchListTile>(tile).value, isTrue);
    }
    expect(host.login, isTrue);
    expect(controller.silentStart && controller.autoConnect, isTrue);
    expect(saves, 2);
    host.failLogin = true;
    final loginTile = find.widgetWithText(SwitchListTile, '开机启动');
    await tester.scrollUntilVisible(loginTile, -160, scrollable: settingsList);
    await tester.pumpAndSettle();
    await tester.tap(loginTile);
    await tester.pumpAndSettle();
    expect(find.text('开机启动设置未保存'), findsOneWidget);
    expect(tester.widget<SwitchListTile>(loginTile).value, isTrue);
    controller.startOnLaunch();
    expect(host.links, isEmpty);
    await tester.pumpWidget(const SizedBox());
    finish();
  });

  testWidgets('从托盘重新附加只请求完整快照，丢弃旧增量并恢复订阅版本', (tester) async {
    setup();
    controller.resumeHost(attached: true, tun: true, lost: false);
    await tester.pump();
    expect(host.link.sent.single['action'], 'snapshot');
    host.link.emit({...active, 'progress_only': true});
    expect(controller.snapshot.phase, VpnPhase.connecting);
    host.link.emit({
      ...ready,
      ...active,
      'source_revision': 7,
      'resumed': true,
      'rates': {'up': 200, 'down': 321, 'valid': true, 'elapsed': 42},
    });
    expect(controller.snapshot.phase, VpnPhase.noNodes);
    expect(controller.rates.value.down, 321);
    expect(controller.connectedSeconds, greaterThanOrEqualTo(42));
    host.link.emit({
      ...active,
      'source_revision': 6,
      'rates': {'up': 0, 'down': 1, 'valid': true, 'elapsed': 1},
    });
    expect(controller.rates.value.down, 321);
    expect(host.link.sent, hasLength(1));
    finish();
  });

  testWidgets('只对重复直连失败提供临时代理，不修改持久规则', (tester) async {
    setup();
    await start(tester);
    host.link.emit({
      ...active,
      'failures': [
        {'host': 'a.example.org', 'count': 1},
        {'host': 'b.example.org', 'count': 2},
      ],
    });
    expect(controller.snapshot.suggestions.single.host, 'b.example.org');
    controller.temporaryRule('b.example.org');
    expect(host.link.sent.last['action'], 'temporary');
    expect(rules.rules, isEmpty);
    finish();
  });

  testWidgets('静默自动连接仅发起一次，显示主窗口不会停用，未启用订阅保持为空', (tester) async {
    setup(autoConnect: true, silentStart: true);
    controller.setVisibility(hidden: true, light: true);
    controller.startOnLaunch();
    controller.startOnLaunch();
    await tester.pump();
    expect(host.lastTun, isTrue);
    host.link.emit(ready);
    expect(host.link.sent.single, containsPair('quick_start', true));
    expect(host.link.sent.single['light'], isTrue);
    expect(host.link.sent.single['sources'], isEmpty);
    host.link.emit(active);
    controller.setVisibility(hidden: false, light: false);
    controller.startOnLaunch();
    expect(host.links, hasLength(1));
    expect(controller.snapshot.phase, VpnPhase.noNodes);
    finish();
  });

  testWidgets('登录时服务未启动则有限重试，手动取消后不再拉起', (tester) async {
    setup(autoConnect: true);
    controller.startOnLaunch();
    await tester.pump();
    const waiting = {
      'state': 'failed',
      'service': {'status': 'stopped'},
    };
    host.link.emit(waiting);
    expect(controller.recovering, isTrue);
    await tester.pump(const Duration(seconds: 1));
    expect(host.links, hasLength(2));
    host.link.emit(waiting);
    controller.toggle();
    await tester.pump(const Duration(seconds: 15));
    expect(controller.snapshot.phase, VpnPhase.stopped);
    expect(host.links, hasLength(2));
    finish();
  });

  testWidgets('自动连接遵循已保存的系统代理模式', (tester) async {
    setup(autoConnect: true, useTun: false);
    controller.startOnLaunch();
    await tester.pump();
    expect(host.lastTun, isFalse);
    host.link.emit({'state': 'stopped'});
    expect(host.link.sent.single['quick_start'], isTrue);
    expect(host.link.sent.single.containsKey('group_rules'), isFalse);
    finish();
  });

  testWidgets('托盘复用节点标签，重复打开只订阅一次，返回首页取消详情', (tester) async {
    setup();
    await start(tester);
    final shell = GlobalKey<ClientShellState>();
    await tester.pumpWidget(
      MaterialApp(
        theme: buildDarkTheme(),
        home: HomePage(
          shellKey: shell,
          controller: controller,
          windowsProxy: controller,
          subscriptions: subscriptions,
          rules: rules,
          themeMode: ThemeMode.dark,
          onThemeModeChanged: (_) {},
        ),
      ),
    );
    await tester.tap(find.text('规则'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('命中预览'));
    await tester.pumpAndSettle();
    shell.currentState!.openNodes();
    await tester.pumpAndSettle();
    expect(find.byType(AlertDialog), findsOneWidget);
    expect(find.byType(NodesPage, skipOffstage: false), findsNothing);
    await tester.tap(find.text('关闭'));
    await tester.pumpAndSettle();
    for (var i = 0; i < 2; i++) {
      shell.currentState!.openNodes();
      await tester.pumpAndSettle();
    }
    expect(find.byType(NodesPage, skipOffstage: false), findsOneWidget);
    expect(find.text('首页'), findsOneWidget);
    expect(host.link.sent.last, {'action': 'measurements', 'details': true});
    await tester.tap(find.text('首页'));
    await tester.pumpAndSettle();
    expect(host.link.sent.last, {'action': 'measurements', 'details': false});
    expect(
      host.link.sent.where((event) => event['action'] == 'measurements'),
      hasLength(2),
    );
    await tester.pumpWidget(const SizedBox());
    finish();
  });

  testWidgets('窄屏展示已测可用率、延迟、最近成功与降频状态', (tester) async {
    tester.view.devicePixelRatio = 1;
    tester.view.physicalSize = const Size(320, 680);
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);
    setup();
    subscriptions.addManualSource('https://example.com/private-path');
    final id = subscriptions.sources.single.id;
    await start(tester);
    host.link.emit({
      ...active,
      'background': {
        'stage': 'done',
        'completed': 30,
        'total': 20000,
        'deferred': 19970,
        'source_status': {
          id: {
            'count': 20000,
            'tested': 30,
            'passed': 1,
            'average_ms': 210,
            'last_success': '2026-12-24T10:00:00Z',
            'review_at': '2026-12-24T10:30:00Z',
            'low_rounds': 3,
            'reduced': true,
          },
        },
      },
    });
    await tester.pumpWidget(
      MaterialApp(
        theme: buildDarkTheme(),
        home: SubscriptionsPage(controller: subscriptions, windows: controller),
      ),
    );
    expect(find.textContaining('可用率 3.3%'), findsOneWidget);
    expect(find.textContaining('平均 210 ms'), findsOneWidget);
    expect(find.textContaining('最近成功'), findsOneWidget);
    expect(find.textContaining('已降频'), findsOneWidget);
    expect(find.textContaining('private-path'), findsNothing);
    expect(controller.background.deferred, 19970);
    expect(tester.takeException(), isNull);
    await tester.pumpWidget(const SizedBox());
    finish();
  });

  testWidgets('订阅失败详情按需显示，列表与详情均隐藏手动 URL', (tester) async {
    setup();
    subscriptions.addManualSource('https://example.com/private-path');
    final id = subscriptions.sources.single.id;
    await start(tester);
    host.link.emit({
      ...active,
      'background': {
        'stage': 'done',
        'completed': 0,
        'total': 0,
        'source_status': {
          id: {
            'failed': '2026-12-24T10:00:00Z',
            'reason': 'blocked_dns',
            'failures': 2,
          },
        },
      },
    });
    await tester.pumpWidget(
      MaterialApp(
        theme: buildDarkTheme(),
        home: SubscriptionsPage(controller: subscriptions, windows: controller),
      ),
    );
    expect(find.text('失败'), findsOneWidget);
    expect(find.textContaining('虚拟地址'), findsNothing);
    expect(find.textContaining('private-path'), findsNothing);
    await tester.tap(find.text('失败'));
    await tester.pumpAndSettle();
    expect(find.textContaining('虚拟地址'), findsOneWidget);
    expect(find.textContaining('private-path'), findsNothing);
    await tester.pumpWidget(const SizedBox());
    finish();
  });

  testWidgets('同阶段增量计数只刷新进度，隐藏时不刷新，节点选择保持不变', (tester) async {
    setup();
    await start(tester);
    var pages = 0, counters = 0;
    controller.addListener(() => pages++);
    controller.measurementProgress.addListener(() => counters++);
    void progress(int completed) => host.link.emit({
      ...active,
      'progress_only': true,
      'background': {'stage': 'https', 'completed': completed, 'total': 10},
    });
    final before = controller.snapshot;
    progress(1);
    progress(2);
    expect(pages, 1);
    expect(counters, 1);
    expect(controller.snapshot, same(before));
    controller.setVisibility(hidden: true, light: false);
    progress(3);
    expect(counters, 1);
    expect(controller.background.completed, 3);
    controller.setVisibility(hidden: false, light: false);
    expect(pages, 2);
    finish();
  });

  testWidgets('首次打开仅为启用的来源准备节点，订阅变化合并处理', (tester) async {
    setup();
    controller.startOnLaunch();
    await tester.pump(const Duration(seconds: 1));
    expect(host.measurements, 0);
    subscriptions.addManualSource('https://example.com/one');
    subscriptions.addManualSource('https://example.com/two');
    await tester.pump(const Duration(seconds: 1));
    expect(host.measurements, 1);
    controller.startOnLaunch();
    await tester.pump(const Duration(seconds: 1));
    expect(host.measurements, 1);
    expect(host.links, isEmpty);
    finish();
  });

  testWidgets('启动时已有订阅会自动准备，立即连接时只运行会话内探测', (tester) async {
    setup();
    subscriptions.addManualSource('https://example.com/one');
    controller.startOnLaunch();
    await tester.pump(const Duration(seconds: 1));
    expect(host.measurements, 1);
    finish();
    setup();
    subscriptions.addManualSource('https://example.com/two');
    controller.startOnLaunch();
    await start(tester);
    await tester.pump(const Duration(seconds: 1));
    expect(host.measurements, 0);
    expect(host.link.sent.single['quick_start'], isTrue);
    finish();
  });

  testWidgets('未启用来源时引导添加订阅，不擅自开启', (tester) async {
    setup();
    await home(tester);
    expect(find.textContaining('初始化'), findsNothing);
    await tester.tap(find.text('管理订阅'));
    await tester.pumpAndSettle();
    expect(find.byType(SubscriptionsPage), findsOneWidget);
    expect(subscriptions.sources, isEmpty);
    expect(host.links, isEmpty);
    await tester.pumpWidget(const SizedBox());
    finish();
  });

  testWidgets('部分订阅返回即可查看，逐节点测试不清空已到列表', (tester) async {
    setup();
    subscriptions.addManualSource('https://example.com/feed');
    await start(tester);
    controller.watchMeasurements(true);
    host.link.emit({
      ...active,
      'progress_only': true,
      'background': {
        'stage': 'subscriptions',
        'completed': 1,
        'total': 2,
        'nodes': [
          {
            'name': '样例',
            'id': 'a',
            'protocol': 'trojan',
            'at': '2026-12-01T00:00:00Z',
            'latency_ms': 0,
            'sources': [subscriptions.sources.single.id],
            'status': 'queued',
          },
        ],
      },
    });
    await tester.pump();
    final rows = controller.background.nodes;
    expect(rows.single.status, 'queued');
    host.link.emit({
      ...active,
      'progress_only': true,
      'background': {
        'stage': 'subscriptions',
        'completed': 2,
        'total': 2,
        'inventory_delta': true,
      },
    });
    await tester.pump();
    expect(controller.background.nodes, same(rows));
    host.link.emit({
      ...active,
      'progress_only': true,
      'background': {
        'stage': 'https',
        'completed': 0,
        'total': 1,
        'tests': {
          'a': {'status': 'testing'},
        },
      },
    });
    await tester.pump();
    expect(controller.background.nodes, same(rows));
    expect(controller.background.tests['a']?.status, 'testing');
    host.link.emit({
      ...active,
      'progress_only': true,
      'background': {
        'stage': 'subscriptions',
        'completed': 1,
        'total': 2,
        'inventory_delta': true,
        'removed': ['a'],
        'nodes': [
          {
            'name': '新节点',
            'id': 'b',
            'protocol': 'trojan',
            'at': '2026-12-01T00:00:00Z',
            'latency_ms': 0,
            'sources': [subscriptions.sources.single.id],
            'status': 'queued',
          },
        ],
      },
    });
    await tester.pump();
    expect(controller.background.nodes.single.id, 'b');
    expect(controller.background.tests, isEmpty);
    controller.watchMeasurements(false);
    finish();
  });

  testWidgets('当前节点只浏览进度和结果，停止后保留结果', (tester) async {
    setup();
    subscriptions.addManualSource('https://example.com/feed');
    final sourceId = subscriptions.sources.single.id;
    await start(tester);
    host.link.emit({
      ...active,
      'background': {'stage': 'https', 'completed': 0, 'total': 1},
    });
    await home(tester);
    await tester.tap(find.text('查看进度'));
    // The progress indicator intentionally keeps animating.
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 400));
    expect(find.byType(NodesPage), findsOneWidget);
    expect(find.textContaining('初始化'), findsNothing);
    await tester.tap(find.byTooltip('返回'));
    await tester.pumpAndSettle();
    expect(find.text('查看进度'), findsOneWidget);
    host.link.emit({
      ...active,
      'background': {
        'stage': 'done',
        'completed': 0,
        'total': 1,
        'nodes': [
          {
            'name': '排队样例',
            'protocol': 'trojan',
            'at': '2026-12-01T00:00:00Z',
            'latency_ms': 0,
            'sources': [sourceId],
            'status': 'queued',
          },
        ],
      },
    });
    await tester.pumpAndSettle();
    expect(find.text('查看所有节点'), findsOneWidget);
    await tester.tap(find.text('当前节点'));
    await tester.pumpAndSettle();
    expect(find.byType(NodesPage), findsOneWidget);
    expect(find.textContaining('排队样例'), findsOneWidget);
    expect(host.link.sent.where((e) => e['action'] == 'initialize'), isEmpty);
    await tester.tap(find.byTooltip('返回'));
    host.link.emit({'state': 'stopped'});
    await tester.pumpAndSettle();
    expect(find.text('查看所有节点'), findsOneWidget);
    subscriptions.removeManualSource(sourceId);
    await tester.pumpAndSettle();
    expect(find.text('管理订阅'), findsOneWidget);
    await tester.pumpWidget(const SizedBox());
    finish();
  });

  testWidgets('TUN 预热跟随模式，轻量托盘保留，服务升级期间暂停', (tester) async {
    setup(useTun: false, silentStart: true);
    final signals = <bool>[];
    controller.onTrayStatus = () => signals.add(controller.keepTunStandby);
    controller.startOnLaunch();
    expect(controller.keepTunStandby, isFalse);
    controller.setUseTun(true);
    expect(signals.last, isTrue);
    controller.setVisibility(hidden: true, light: true);
    expect(controller.keepTunStandby, isTrue);
    await controller.checkService();
    signals.clear();
    expect(await controller.installService(), isTrue);
    expect(signals, containsAllInOrder([false, true]));
    controller.setUseTun(false);
    expect(signals.last, isFalse);
    expect(controller.snapshot.phase, VpnPhase.stopped);
    expect(host.links, isEmpty);
    finish();
  });

  testWidgets('拒绝旧握手，无数据发送，升级后重新检查', (tester) async {
    setup();
    controller.toggle();
    await tester.pump();
    host.link.emit({'state': 'stopped'});
    expect(host.link.sent, isEmpty);
    expect(host.link.closed, isTrue);
    expect(controller.service.health, ServiceHealth.upgrade);
    expect(await controller.installService(), isTrue);
    expect(controller.service.health, ServiceHealth.ready);
    await start(tester);
    expect(await controller.installService(), isFalse);
    finish();
  });
  testWidgets('取消启动后重新连接不复用过期管道', (tester) async {
    setup();
    host.opening = Completer<void>();
    controller.toggle();
    await tester.pump();
    final old = host.link;
    controller.toggle();
    controller.toggle();
    host.opening!.complete();
    await tester.pump();
    expect(old.closed, isTrue);
    old.emit(ready);
    expect(old.sent, isEmpty);
    expect(host.links, hasLength(2));
    host.link.emit(ready);
    host.link.emit({'state': 'direct', 'tunnel': true});
    expect(controller.snapshot.phase, VpnPhase.failed);
    finish();
  });
  testWidgets('启动中编辑、合并后续修改、忽略迟到确认，拒绝时回滚', (tester) async {
    setup();
    controller.toggle();
    await tester.pump();
    rules.addUserRule('first.example');
    host.link.emit(ready);
    expect(host.link.sent.single['rules'], isEmpty);
    host.link.emit(active);
    expect(host.link.sent.last['revision'], 1);
    controller.setGameRegion('JP');
    expect(host.link.sent, hasLength(2));
    host.link.ack(99, true);
    expect(saves, 0);
    host.link.ack(1, true);
    expect(saves, 1);
    expect(controller.savedRules.single.domain, 'first.example');
    expect(host.link.sent.last['revision'], 2);
    host.link.ack(1, false);
    expect(controller.rulePending, isTrue);
    host.link.ack(2, false);
    expect(controller.gameRegion, '');
    expect(controller.rulePending, isFalse);
    expect(errors, 1);
    rules.addUserRule('second.example');
    host.link.ack(3, false);
    expect(rules.rules.single.domain, 'first.example');
    expect(saves, 1);
    finish();
  });
  testWidgets('离线校验失败不保存，在线确认超时关闭连接', (tester) async {
    setup();
    host.valid = false;
    rules.addUserRule('first.example');
    await tester.pump();
    expect(rules.rules, isEmpty);
    expect(saves, 0);
    host.valid = true;
    rules.addUserRule('second.example');
    await tester.pump();
    expect(saves, 1);
    await start(tester);
    rules.addUserRule('third.example');
    await tester.pump(const Duration(seconds: 21));
    expect(host.link.closed, isTrue);
    expect(controller.snapshot.phase, VpnPhase.failed);
    expect(rules.rules.single.domain, 'second.example');
    finish();
  });
  for (final reason in ['resume', 'network', 'engine']) {
    testWidgets('$reason 恢复使用新会话，手动停止取消恢复', (tester) async {
      setup();
      await start(tester);
      final old = host.link;
      old.emit({'state': 'failed', 'retry': reason});
      expect(controller.grouped, isFalse);
      expect(controller.snapshot.phase, VpnPhase.connecting);
      await tester.pump(const Duration(milliseconds: 99));
      expect(host.links, hasLength(1));
      await tester.pump(const Duration(milliseconds: 1));
      expect(host.links, hasLength(2));
      old.emit(active);
      expect(controller.snapshot.phase, VpnPhase.connecting);
      host.link.emit(ready);
      expect(host.link.sent.single['recovering'], true);
      host.link.emit(active);
      host.link.emit({'state': 'failed', 'retry': reason});
      controller.toggle();
      await tester.pump(const Duration(seconds: 10));
      expect(controller.snapshot.phase, VpnPhase.stopped);
      expect(host.links, hasLength(2));
      finish();
    });
  }
  testWidgets('首次快速重连允许用户取消，系统代理保留普通退避', (tester) async {
    setup();
    await start(tester);
    host.link.emit({'state': 'failed', 'retry': 'network'});
    controller.toggle();
    await tester.pump(const Duration(seconds: 2));
    expect(host.links, hasLength(1));
    expect(controller.snapshot.phase, VpnPhase.stopped);
    finish();

    setup(useTun: false);
    await start(tester);
    host.link.emit({'state': 'failed', 'retry': 'engine'});
    await tester.pump(const Duration(milliseconds: 999));
    expect(host.links, hasLength(1));
    await tester.pump(const Duration(milliseconds: 1));
    expect(host.links, hasLength(2));
    finish();
  });
  testWidgets('连续异常达到上限后停止重试', (tester) async {
    setup();
    await start(tester);
    for (final delay in [1, 3, 8, 20, 45]) {
      host.link.emit({'state': 'failed', 'retry': 'network'});
      await tester.pump(Duration(seconds: delay));
      host.link.emit(ready);
    }
    host.link.emit({'state': 'failed', 'retry': 'network'});
    expect(controller.snapshot.phase, VpnPhase.failed);
    expect(host.links, hasLength(6));
    finish();
  });
  testWidgets('运行中更新来源不重建隧道，忽略旧来源确认', (tester) async {
    setup();
    await start(tester);
    final old = host.link;
    subscriptions.addManualSource('https://one.example/list');
    subscriptions.addManualSource('https://two.example/list');
    subscriptions.setEnabled(subscriptions.sources.first.id, false);
    expect(old.sent.map((item) => item['action']), [
      'start',
      'sources',
      'sources',
      'sources',
    ]);
    old.emit({...active, 'source_revision': 1, 'state': 'running'});
    expect(controller.snapshot.phase, VpnPhase.noNodes);
    old.emit({...active, 'source_revision': 3});
    await tester.pump(const Duration(seconds: 21));
    expect(controller.snapshot.phase, VpnPhase.noNodes);
    expect(host.links, hasLength(1));
    final sources = host.link.sent.last['sources'] as List;
    expect(sources.single['url'], 'https://two.example/list');
    finish();
  });

  testWidgets('恢复握手超时或路由清理失败后不再自动启动', (tester) async {
    setup();
    await start(tester);
    host.link.emit({'state': 'failed', 'retry': 'network'});
    await tester.pump(const Duration(seconds: 1));
    await tester.pump(const Duration(seconds: 31));
    expect(controller.snapshot.phase, VpnPhase.failed);
    expect(host.link.closed, isTrue);
    await start(tester);
    host.link.emit({'state': 'failed', 'message': 'Windows TUN 路由尚未释放'});
    await tester.pump(const Duration(seconds: 46));
    expect(host.links, hasLength(3));
    expect(controller.snapshot.phase, VpnPhase.failed);
    finish();
  });

  testWidgets('轻量模式隐藏界面且保留会话，退出等待清理', (tester) async {
    setup();
    await start(tester);
    int changes = 0;
    controller.addListener(() => changes++);
    controller.setVisibility(hidden: true, light: true);
    expect(host.link.sent.last, {'action': 'light', 'light': true});
    host.link.emit(active);
    expect(changes, 0);
    expect(host.link.closed, isFalse);
    controller.setVisibility(hidden: false, light: false);
    expect(changes, 1);
    expect(host.link.sent.last['light'], isFalse);
    final shutdown = controller.shutdown();
    expect(host.link.sent.last['action'], 'stop');
    host.link.emit({'state': 'stopped'});
    expect(await shutdown, isTrue);
    expect(host.link.closed, isTrue);
    finish();
  });

  testWidgets('增量帧保留候选，显式空列表清除旧候选', (tester) async {
    setup();
    await start(tester);
    const candidate = {'id': 'x', 'name': 'sample', 'latency_ms': 25};
    host.link.emit({
      ...active,
      'groups': [
        {
          'group': 'proxy',
          'nodes': [candidate],
        },
      ],
    });
    final before = controller.groups.first.nodes;
    host.link.emit({
      ...active,
      'reuse_nodes': true,
      'groups': [
        {'group': 'proxy'},
      ],
    });
    expect(controller.groups.first.nodes, same(before));
    expect(controller.snapshot.nodes.single.id, 'x');
    host.link.emit({
      ...active,
      'groups': [
        {'group': 'proxy'},
      ],
    });
    expect(controller.snapshot.nodes, isEmpty);
    finish();
  });

  testWidgets('最后一个节点页离开后只保留汇总，再次进入可重取明细', (tester) async {
    setup();
    await start(tester);
    controller.watchMeasurements(true);
    controller.watchMeasurements(true);
    const report = {
      ...active,
      'background': {
        'stage': 'done',
        'completed': 1,
        'total': 1,
        'nodes': [
          {
            'name': '样例',
            'protocol': 'trojan',
            'at': '2026-12-01T00:00:00Z',
            'latency_ms': 20,
            'sources': ['fixture'],
          },
        ],
      },
    };
    host.link.emit(report);
    controller.watchMeasurements(false);
    expect(controller.background.nodes, hasLength(1));
    controller.watchMeasurements(false);
    expect(controller.measurement.nodes, isEmpty);
    expect(controller.background.nodes, isEmpty);
    expect(controller.measurement.completed, 1);
    expect(controller.hasInitializedNodes, isTrue);
    controller.watchMeasurements(true);
    expect(host.link.sent.last['details'], isTrue);
    host.link.emit(report);
    expect(controller.background.nodes.single.name, '样例');
    controller.watchMeasurements(false);
    finish();
  });

  testWidgets('详情只在节点页订阅，诊断仅使用已知故障分类', (tester) async {
    setup();
    await start(tester);
    controller.watchMeasurements(true);
    controller.watchMeasurements(true);
    controller.watchMeasurements(false);
    expect(host.link.sent.last, {'action': 'measurements', 'details': true});
    controller.watchMeasurements(false);
    expect(host.link.sent.last, {'action': 'measurements', 'details': false});
    expect(host.link.sent, hasLength(3));
    final status = SourceSyncStatus.fromJson({
      'reason': 'timeout',
      'score': 43,
      'tested': 3,
      'passed': 1,
      'failures': 2,
      'average_ms': 70,
    });
    expect(status.advice, contains('超时'));
    expect(status.score, 43);
    expect(status.average, 70);
    expect(status.failures, 2);
    expect(
      SourceSyncStatus.fromJson({'reason': 'unknown detail'}).advice,
      isNull,
    );
    finish();
  });

  testWidgets('来源变更未收到确认时停止，避免继续使用已禁用来源', (tester) async {
    setup();
    await start(tester);
    subscriptions.addManualSource('https://one.example/list');
    await tester.pump(const Duration(seconds: 21));
    expect(controller.snapshot.phase, VpnPhase.failed);
    expect(host.link.closed, isTrue);
    finish();
  });

  testWidgets('配置恢复先原子保存，保存失败不改变会话，运行中禁止恢复', (tester) async {
    setup();
    var applied = 0;
    Future<bool> restore(bool ok) => controller.restoreSettings(
      restored: [],
      region: 'US',
      save: () async => ok,
      apply: () => applied++,
    );
    expect(await restore(false), isFalse);
    expect(controller.savedRegion, '');
    expect(applied, 0);
    expect(await restore(true), isTrue);
    expect(controller.savedRegion, 'US');
    expect(controller.rulePending, isFalse);
    await start(tester);
    expect(await restore(true), isFalse);
    expect(applied, 1);
    finish();
  });

  testWidgets('停用期间忽略旧活动状态并等待停止确认', (tester) async {
    setup();
    await start(tester);
    controller.toggle();
    expect(host.link.sent.last['action'], 'stop');
    host.link.emit(active);
    expect(controller.snapshot.phase, VpnPhase.connecting);
    host.link.emit({'state': 'stopped'});
    expect(controller.snapshot.phase, VpnPhase.stopped);
    finish();
  });
}
