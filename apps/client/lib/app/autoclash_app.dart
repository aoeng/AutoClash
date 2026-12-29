import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart' show MethodChannel, MethodCall;

import '../features/home/domain/vpn_snapshot.dart';
import '../features/home/presentation/widgets/home_top_bar.dart';

import '../features/home/application/native_vpn_controller.dart';
import '../features/home/application/native_vpn_transport.dart';
import '../features/home/application/windows_proxy_controller.dart';
import '../features/home/presentation/home_page.dart';
import '../features/rules/application/rules_controller.dart';
import '../features/rules/application/preview_rules.dart';
import '../features/rules/domain/proxy_domain_rule.dart';
import '../features/subscriptions/application/subscriptions_controller.dart';
import '../features/subscriptions/domain/subscription_source.dart';
import '../features/settings/application/android_update_host.dart';
import '../features/settings/application/android_updates.dart';
import '../features/settings/application/mac_settings.dart';
import '../features/settings/application/windows_maintenance.dart';
import 'app_theme.dart';
import '../features/home/domain/node_policy.dart';
import 'preference_writer.dart';

class AutoClashApp extends StatefulWidget {
  const AutoClashApp({this.bundledSources = const [], super.key});

  final List<SubscriptionSource> bundledSources;

  @override
  State<AutoClashApp> createState() => _AutoClashAppState();
}

class _AutoClashAppState extends State<AutoClashApp> {
  final _messenger = GlobalKey<ScaffoldMessengerState>();
  void _notice(String message) {
    _messenger.currentState
      ?..hideCurrentSnackBar()
      ..showSnackBar(SnackBar(content: Text(message)));
  }

  ThemeMode _themeMode = ThemeMode.dark;
  late final _lightTheme = buildLightTheme();
  late final _darkTheme = buildDarkTheme();
  late final PreviewRulesController _rules;
  late final PreviewSubscriptionsController _subscriptions;
  NativeVpnController? _native;
  WindowsProxyController? _windowsProxy;
  File? _publicSourcePreferences;
  WindowsMaintenance? _maintenance;
  AndroidUpdates? _androidUpdates;
  bool _configured = false;
  Timer? _sleepTimer;
  List<Object?>? _wake;
  String _pendingAction = '';
  bool _saveFailed = false;
  static const _mac = MacSettings.channel;
  MacSettings? _macSettings;
  VpnPhase? _lastMacPhase;
  late final _writer = PreferenceWriter(_writePreferences, () {
    _saveFailed = true;
    if (mounted) _notice('无法保存设置，重新打开后将使用上次保存的配置');
  });

  String get _helperPath =>
      Platform.environment['AUTOCLASH_WINDOWS_HELPER'] ??
      '${File(Platform.resolvedExecutable).parent.path}${Platform.pathSeparator}autoclash-proxy.exe';

  @override
  void initState() {
    super.initState();
    if (Platform.isMacOS) {
      _mac.setMethodCallHandler(_macAction);
      unawaited(_loadMac());
      return;
    }
    if (!Platform.isWindows) {
      _configure(const {}, widget.bundledSources);
      if (Platform.isAndroid) {
        _androidUpdates = AndroidUpdates(AndroidUpdateHost(), _notice);
        unawaited(_androidUpdates!.init());
      }
      return;
    }
    // Decide whether to show the window only after reading silent_start.
    WidgetsBinding.instance.deferFirstFrame();
    unawaited(_loadWindows());
  }

  Future<void> _loadMac() async {
    Payload prefs = const {};
    var available = false;
    final desktop =
        await _mac
            .invokeMethod<bool>('desktopMode')
            .catchError((Object _) => false) ==
        true;
    try {
      final raw = await _mac
          .invokeMethod<String>('readPreferences')
          .timeout(const Duration(seconds: 8));
      if (raw != null) {
        prefs = jsonDecode(raw) as Payload;
        available = true;
      }
    } on Object {
      // Never overwrite a temporarily unavailable keychain with defaults.
    }
    if (!mounted) return;
    final ids = prefs['public_ids'];
    final enabled = ids is List ? ids.whereType<String>().toSet() : <String>{};
    final settings = MacSettings(
      mode: desktop
          ? (prefs['mode'] == 'tun' ? MacMode.tun : MacMode.proxy)
          : null,
      available: available,
      silentStart: prefs['silent_start'] == true,
      autoConnect: prefs['auto_connect'] == true,
      onChanged: _savePreferences,
      revoke: () => _native!.revoke(),
      notice: _notice,
    );
    _macSettings = settings;
    unawaited(settings.syncLogin());
    setState(() {
      _configure(prefs, [
        for (final source in widget.bundledSources)
          source.copyWith(enabled: enabled.contains(source.id)),
        ..._restoreManualSources(prefs['sources']),
      ]);
    });
    _rules.addListener(_savePreferences);
    _subscriptions.addListener(_savePreferences);
    _native!.addListener(_syncMacMenu);
    _syncMacMenu();
    if (!available) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted) _notice('无法读取钥匙串，本次更改仅在当前会话有效');
      });
    }
  }

  Future<void> _macAction(MethodCall call) async {
    if (!mounted) return;
    switch (call.method) {
      case 'toggle':
        _native?.toggle();
      case 'nodes':
        _shell.currentState?.openNodes();
      case 'flush':
        await _writer.flush();
    }
  }

  void _syncMacMenu() {
    final phase = _native!.snapshot.phase;
    if (phase == _lastMacPhase) return;
    _lastMacPhase = phase;
    _macSettings?.allowSwitch(
      phase == VpnPhase.stopped || phase == VpnPhase.failed,
    );
    unawaited(
      _mac.invokeMethod<void>('state', phase.name).catchError((Object _) {}),
    );
  }

  Future<void> _loadWindows() async {
    final localAppData = Platform.environment['LOCALAPPDATA'];
    if (localAppData != null && localAppData.isNotEmpty) {
      _publicSourcePreferences = File(
        '$localAppData\\AutoClash\\enabled-public-sources.json',
      );
    }
    try {
      final (preferences, catalog, legacyIds) = await (
        _readPreferences(),
        _readCatalog(),
        _readPublicSources(),
      ).wait;
      if (!mounted) return;
      try {
        final status = await _tray.invokeListMethod<Object?>('wakeState');
        if (status != null && status.length == 6 && status.first == true) {
          _wake = status;
        }
      } on Object {
        // Older hosts and widget previews don't own persistent sessions.
      }
      if (!mounted) return;
      final publicIds = preferences['public_ids'];
      final enabled = publicIds is List
          ? publicIds.whereType<String>().toSet()
          : legacyIds;
      setState(() {
        _configure(preferences, [
          for (final source in catalog)
            source.copyWith(enabled: enabled.contains(source.id)),
          ..._restoreManualSources(preferences['sources']),
        ]);
      });
    } finally {
      WidgetsBinding.instance.allowFirstFrame();
    }
  }

  void _configure(Payload preferences, List<SubscriptionSource> sources) {
    _themeMode = ThemeMode.values.firstWhere(
      (mode) => mode.name == preferences['theme'],
      orElse: () => ThemeMode.dark,
    );
    _rules = PreviewRulesController(
      initialRules: _restoreRules(preferences['rules']),
    );
    _subscriptions = PreviewSubscriptionsController(
      initialSources: sources,
      publicCdn: preferences['no_public_cdn'] != true,
      onPublicSourcesChanged: Platform.isWindows
          ? (_) => _savePreferences()
          : null,
      onManualSourcesChanged: Platform.isWindows ? _savePreferences : null,
    );
    if (Platform.isWindows) {
      _windowsProxy = WindowsProxyController(
        rules: _rules,
        subscriptions: _subscriptions,
        nodePolicy: NodePolicy.decode(preferences['node_policy']),
        gameRegion: preferences['game_region'] is String
            ? preferences['game_region'] as String
            : '',
        silentStart: preferences['silent_start'] == true,
        autoConnect: preferences['auto_connect'] == true,
        useTun: preferences['system_proxy'] != true,
        onPreferencesChanged: _savePreferences,
        onRuleFailure: () => _notice('规则未生效，已恢复上一次确认的配置'),
      );
      _maintenance = WindowsMaintenance(
        snapshot: _preferences,
        restore: _restoreBackup,
        automatic: preferences['auto_update'] == true,
        schedule: (enabled) =>
            _tray.invokeMethod<void>('scheduleUpdate', enabled),
        persist: _savePreferences,
        quit: () => _quit(install: true),
      );
      unawaited(
        _maintenance!.init(
          checkOnStart: _wake == null || _wake![4] == 'update',
        ),
      );
      _tray.setMethodCallHandler(_trayAction);
      _syncFrameTheme();
      final wake = _wake;
      _hidden = _light = wake == null
          ? _windowsProxy!.silentStart
          : wake[1] != true;
      if (wake != null) _pendingAction = wake[4] as String;
      _windowsProxy!.setVisibility(hidden: _hidden, light: _light);
      _windowsProxy!.onTrayStatus = _syncTray;
      if (wake == null) {
        _syncTray();
        _windowsProxy!.startOnLaunch();
      } else {
        _windowsProxy!.resumeHost(
          attached: wake[2] == true,
          tun: wake[3] == true,
          lost: wake[5] == true,
        );
        _syncTray();
      }
    } else {
      _native = NativeVpnController(
        rules: _rules,
        subscriptions: _subscriptions,
        autoConnect: _macSettings?.autoConnect ?? false,
        desktopTun: _macSettings?.mode == null
            ? null
            : () => _macSettings!.mode == MacMode.tun,
        host: Platform.isLinux
            ? LinuxVpnTransport()
            : const PlatformVpnTransport(),
      );
    }
    _configured = true;
  }

  static const _tray = MethodChannel('autoclash/tray');
  final _shell = GlobalKey<ClientShellState>();
  (String, String, bool, bool)? _last;
  bool _hidden = false;
  bool _light = false;
  bool _exiting = false;

  void _planSleep() {
    if (!_hidden ||
        _exiting ||
        !mounted ||
        _saveFailed ||
        _sleepTimer != null) {
      return;
    }
    _sleepTimer = Timer(Duration(seconds: _light ? 2 : 10), () async {
      _sleepTimer = null;
      if (!mounted || !_hidden || _exiting) return;
      if (!_light) {
        await _trayAction(const MethodCall('light'));
        return;
      }
      bool safe() =>
          mounted &&
          _hidden &&
          _light &&
          !_exiting &&
          !_saveFailed &&
          _windowsProxy!.canReleaseView &&
          _maintenance?.busy != true &&
          _maintenance?.ready != true;
      if (!safe()) {
        _planSleep();
        return;
      }
      await _writer.flush();
      if (!safe()) {
        _planSleep();
        return;
      }
      try {
        final suspended = await _tray.invokeMethod<bool>('suspend');
        if (suspended != true && safe()) _planSleep();
      } on Object {
        // The live view remains an ordinary hidden tray client.
        if (safe()) _planSleep();
      }
    });
  }

  void _syncTray() {
    final windows = _windowsProxy!;
    final state = windows.snapshot;
    if (_pendingAction.isNotEmpty && state.phase != VpnPhase.connecting) {
      final intent = _pendingAction;
      _pendingAction = '';
      scheduleMicrotask(() {
        if (mounted) unawaited(_trayAction(MethodCall(intent)));
      });
    }
    _planSleep();
    final label = switch (state.phase) {
      VpnPhase.running => '已开启',
      VpnPhase.noNodes => '已开启 · 全部直连',
      VpnPhase.connecting =>
        windows.stopping
            ? '正在停止'
            : windows.recovering
            ? '正在恢复'
            : '正在连接',
      VpnPhase.failed => '连接失败',
      _ => '已关闭',
    };
    final action = windows.installing || windows.stopping
        ? ''
        : switch (state.phase) {
            VpnPhase.running || VpnPhase.noNodes => '停用连接',
            VpnPhase.connecting => '取消连接',
            _ => '开启连接',
          };
    final latency = state.node?.latencyMs;
    final title =
        'AutoClash · $label${latency == null ? '' : ' · $latency ms'}${_light ? ' · 轻量' : ''}';
    final measure =
        windows.canInitialize && _subscriptions.sources.any((s) => s.enabled);
    final standby = windows.keepTunStandby;
    if (_last == (title, action, measure, standby)) return;
    _last = (title, action, measure, standby);
    unawaited(
      _tray
          .invokeMethod<void>('sync', [
            title,
            action,
            measure,
            windows.silentStart,
            standby,
          ])
          .catchError((Object _) {
            _last = null;
          }),
    );
  }

  Future<void> _trayAction(MethodCall call) async {
    if (!mounted || _exiting) return;
    final windows = _windowsProxy!;
    switch (call.method) {
      case 'minimize':
      case 'show':
      case 'light':
        _sleepTimer?.cancel();
        _sleepTimer = null;
        setState(() {
          _light = call.method == 'light';
          _hidden = call.method != 'show';
        });
        windows.setVisibility(hidden: _hidden, light: _light);
        if (_light) {
          await WidgetsBinding.instance.endOfFrame;
          if (mounted && _light) {
            PaintingBinding.instance.imageCache.clear();
            await _tray.invokeMethod<void>('hide');
          }
        }
      case 'nodes':
        // Restoring from light mode recreates the shell on the next frame.
        await WidgetsBinding.instance.endOfFrame;
        if (mounted && !_light) _shell.currentState?.openNodes();
      case 'measure':
        windows.initializeNodes();
      case 'daily':
        if (_maintenance!.automatic) await _maintenance!.check();
      case 'toggle':
        windows.toggle();
      case 'themeDark':
        _setThemeMode(ThemeMode.dark);
      case 'themeLight':
        _setThemeMode(ThemeMode.light);
      case 'exit':
        await _quit(install: _maintenance!.automatic && _maintenance!.ready);
    }
  }

  Future<bool> _quit({required bool install}) async {
    if (_exiting) return false;
    _exiting = true;
    if (await _windowsProxy!.shutdown()) {
      await _writer.flush();
      if (!install || await _maintenance!.armInstaller()) {
        await _tray.invokeMethod<void>('quit');
        return true;
      }
      _notice('更新文件校验失败，已取消安装');
    }
    _exiting = false;
    await _tray.invokeMethod<void>('restore');
    return false;
  }

  @override
  void dispose() {
    _sleepTimer?.cancel();
    _maintenance?.dispose();
    _androidUpdates?.dispose();
    if (_windowsProxy != null) _tray.setMethodCallHandler(null);
    if (Platform.isMacOS) _mac.setMethodCallHandler(null);
    _macSettings?.dispose();
    _native?.dispose();
    _windowsProxy?.dispose();
    if (_configured) {
      if (Platform.isWindows || Platform.isMacOS) unawaited(_writer.flush());
      _rules.dispose();
      _subscriptions.dispose();
    }
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    if (!_configured || _light) return const SizedBox.shrink();
    final app = TickerMode(
      enabled: !_hidden,
      child: MaterialApp(
        scaffoldMessengerKey: _messenger,
        title: 'AutoClash',
        debugShowCheckedModeBanner: false,
        theme: _lightTheme,
        darkTheme: _darkTheme,
        themeMode: _themeMode,
        home: HomePage(
          shellKey: _shell,
          controller: _windowsProxy ?? _native!,
          themeMode: _themeMode,
          onThemeModeChanged: _setThemeMode,
          windowsProxy: _windowsProxy,
          rules: _rules,
          subscriptions: _subscriptions,
        ),
      ),
    );
    if (_androidUpdates case final updates?) {
      return AndroidUpdateScope(controller: updates, child: app);
    }
    if (_macSettings case final settings?) {
      return MacSettingsScope(controller: settings, child: app);
    }
    final maintenance = _maintenance;
    return maintenance == null
        ? app
        : MaintenanceScope(controller: maintenance, child: app);
  }

  void _syncFrameTheme() {
    unawaited(
      _tray
          .invokeMethod<void>('theme', _themeMode.name)
          .catchError((Object _) {}),
    );
  }

  void _setThemeMode(ThemeMode mode) {
    setState(() => _themeMode = mode);
    if (Platform.isWindows) _syncFrameTheme();
    if (Platform.isWindows || Platform.isMacOS) _savePreferences();
  }

  Future<Payload> _readPreferences() async {
    try {
      final response = await Process.run(_helperPath, const [
        '--read-preferences',
      ], stdoutEncoding: utf8).timeout(const Duration(seconds: 5));
      if (response.exitCode == 0 && (response.stdout as String).isNotEmpty) {
        return jsonDecode(response.stdout as String) as Map<String, dynamic>;
      }
    } on Object {
      // Missing or unreadable preferences use the bundled defaults.
    }
    return const {};
  }

  List<SubscriptionSource> _restoreManualSources(Object? value) {
    if (value is! List) return const [];
    final sources = <SubscriptionSource>[];
    for (final raw in value.whereType<Map<String, dynamic>>()) {
      final id = raw['id'];
      final url = raw['url'];
      if (id is! String || !id.startsWith('manual-') || url is! String) {
        continue;
      }
      final address = Uri.tryParse(url);
      if (address == null ||
          address.scheme != 'https' ||
          address.host.isEmpty ||
          address.userInfo.isNotEmpty ||
          sources.any((source) => source.id == id)) {
        continue;
      }
      sources.add(
        SubscriptionSource(
          id: id,
          name:
              raw['name'] is String && (raw['name'] as String).trim().isNotEmpty
              ? raw['name'] as String
              : address.host,
          publisherRepository: '手动添加',
          formatHint: 'auto-detect',
          lastChecked: '未刷新',
          enabled: raw['enabled'] == true,
          subscriptionUrl: url,
          isManual: true,
        ),
      );
    }
    return sources;
  }

  List<ProxyDomainRule>? _restoreRules(Object? value) {
    if (value is! List) return null;
    final builtin = initialPreviewRules();
    final user = <ProxyDomainRule>[];
    for (final raw in value.whereType<Map<String, dynamic>>()) {
      try {
        final domain = raw['domain'] as String;
        final enabled = raw['enabled'] == true;
        if (raw['kind'] == RuleKind.builtin.name) {
          final index = builtin.indexWhere((rule) => rule.domain == domain);
          if (index >= 0) {
            builtin[index] = builtin[index].copyWith(enabled: enabled);
          }
          continue;
        }
        user.add(
          ProxyDomainRule(
            domain: domain,
            kind: RuleKind.user,
            enabled: enabled,
            scope: RuleScope.values.byName(raw['scope'] as String),
            group: ProxyGroup.values.byName(raw['group'] as String),
            process: raw['process'] as String?,
            transport: RuleTransport.values.byName(raw['transport'] as String),
            port: raw['port'] as int?,
          ),
        );
      } on Object {
        continue;
      }
    }
    return [...builtin, ...user];
  }

  Payload _preferences() => {
    if (_macSettings case final settings?) ...{
      if (settings.mode case final mode?) 'mode': mode.name,
      'silent_start': settings.silentStart,
      'auto_connect': settings.autoConnect,
    },
    if (!_subscriptions.publicCdn) 'no_public_cdn': true,
    'public_ids': [
      for (final s in _subscriptions.sources)
        if (!s.isManual && s.enabled) s.id,
    ],
    'auto_update': _maintenance?.automatic ?? false,
    'theme': _themeMode.name,
    'game_region': _windowsProxy?.savedRegion ?? '',
    'sources': [
      for (final source in _subscriptions.sources)
        if (source.isManual)
          {
            'id': source.id,
            if (source.name != Uri.tryParse(source.subscriptionUrl)?.host)
              'name': source.name,
            'url': source.subscriptionUrl,
            'enabled': source.enabled,
          },
    ],
    'rules': [
      for (final rule in _windowsProxy?.savedRules ?? _rules.rules)
        {
          'domain': rule.domain,
          'kind': rule.kind.name,
          'enabled': rule.enabled,
          'scope': rule.scope.name,
          'group': rule.group.name,
          'process': ?rule.process,
          'transport': rule.transport.name,
          'port': ?rule.port,
        },
    ],
  };

  Future<bool> _writePreferences(Payload prefs) async {
    try {
      if (Platform.isMacOS) {
        return await _mac.invokeMethod<bool>(
              'writePreferences',
              jsonEncode(prefs),
            ) ==
            true;
      }
      final process = await Process.start(_helperPath, const ['--preferences']);
      unawaited(process.stderr.drain<void>());
      final result = process.stdout.transform(utf8.decoder).join();
      process.stdin.writeln(jsonEncode(prefs));
      await process.stdin.close();
      return await process.exitCode == 0 && (await result).trim() == 'true';
    } on Object {
      return false;
    }
  }

  // Local launch flags never enter portable backups.
  Payload _localPreferences(Payload prefs) => {
    ...prefs,
    'node_policy': _windowsProxy!.savedNodePolicy.encode(),
    'silent_start': _windowsProxy!.silentStart,
    'auto_connect': _windowsProxy!.autoConnect,
    'system_proxy': !_windowsProxy!.useTun,
  };

  void _savePreferences() {
    if (Platform.isMacOS) {
      if (_macSettings?.available != true) return;
      _writer.schedule(_preferences());
      // The system can terminate the application without opening the menu.
      unawaited(_writer.flush());
    } else {
      _writer.schedule(_localPreferences(_preferences()));
    }
  }

  Future<bool> _restoreBackup(Payload prefs) async {
    final rules = _restoreRules(prefs['rules']);
    final manual = _restoreManualSources(prefs['sources']);
    final ids = (prefs['public_ids'] as List).cast<String>().toSet();
    final theme = ThemeMode.values.byName(prefs['theme'] as String);
    final public = [
      for (final s in _subscriptions.sources)
        if (!s.isManual) s.copyWith(enabled: ids.contains(s.id)),
    ];
    if (rules == null || manual.length != (prefs['sources'] as List).length) {
      return false;
    }
    final next = {
      ...prefs,
      'auto_update': _maintenance!.automatic,
      'public_ids': [
        for (final s in public)
          if (s.enabled) s.id,
      ],
    };
    return _windowsProxy!.restoreSettings(
      restored: rules,
      region: prefs['game_region'] as String? ?? '',
      save: () => _writer.replace(_localPreferences(next)),
      apply: () {
        _subscriptions.restoreSources([
          ...public,
          ...manual,
        ], publicCdn: prefs['no_public_cdn'] != true);
        setState(() => _themeMode = theme);
        _syncFrameTheme();
      },
    );
  }

  Future<List<SubscriptionSource>> _readCatalog() async {
    final directory = File(_helperPath).parent.path;
    try {
      return readCatalog(
        await File('$directory\\source-catalog.json').readAsString(),
      );
    } on Object {
      return const [];
    }
  }

  Future<Set<String>> _readPublicSources() async {
    try {
      final contents = await _publicSourcePreferences?.readAsString();
      final decoded = contents == null ? null : jsonDecode(contents);
      return decoded is List ? decoded.whereType<String>().toSet() : {};
    } on FileSystemException {
      return {};
    } on FormatException {
      return {};
    }
  }
}
