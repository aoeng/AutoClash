import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/foundation.dart';

import '../../rules/application/rules_controller.dart';
import '../../rules/domain/proxy_domain_rule.dart';
import '../../subscriptions/application/subscriptions_controller.dart';
import '../domain/node_measurement.dart';
import '../domain/node_policy.dart';
import '../domain/session_rates.dart';
import '../domain/vpn_snapshot.dart';
import 'vpn_controller.dart';
import 'windows_host.dart';

typedef _Policy = ({
  List<ProxyDomainRule> rules,
  String region,
  NodePolicy nodes,
  int revision,
});

class DiagnosticEvent {
  DiagnosticEvent(this.message) : at = DateTime.now();
  final DateTime at;
  final String message;
}

class SourceSyncStatus {
  SourceSyncStatus.fromJson(Map<String, dynamic> raw)
    : updated = _time(raw['updated']),
      failed = _time(raw['failed']),
      next = _time(raw['next']),
      count = raw['count'] as int? ?? 0,
      tested = raw['tested'] as int? ?? 0,
      passed = raw['passed'] as int? ?? 0,
      failures = raw['failures'] as int? ?? 0,
      average = raw['average_ms'] as int? ?? 0,
      score = raw['score'] as int?,
      reason = raw['reason'] as String?;

  final int passed, failures, average, tested;
  final int? score;
  final String? reason;
  String? get advice => switch (reason) {
    'format' => '未解析到支持的节点，请检查订阅格式或更换来源',
    'blocked_dns' => '订阅域名解析到私网或虚拟地址，请检查其他 VPN 的 DNS 设置后重试',
    'address' => '地址或跳转不符合要求，请检查 HTTPS 链接',
    'http' => '订阅服务器拒绝请求或返回错误，请确认链接仍有效',
    'size' => '订阅文件过大，请改用较小的节点清单',
    'timeout' => '刷新超时，请检查网络或等待自动重试',
    'network' => '下载失败，请检查网络与 DNS 后重试',
    _ => null,
  };

  final DateTime? updated;
  final DateTime? failed;
  final DateTime? next;
  final int count;

  static DateTime? _time(Object? value) {
    if (value is! String || value.startsWith('0001-')) return null;
    return DateTime.tryParse(value)?.toLocal();
  }
}

class WindowsNodeGroup {
  const WindowsNodeGroup(this.group, this.node, this.nodes, this.manual);

  final ProxyGroup group;
  final ProxyNode? node;
  final List<ProxyNode> nodes;
  final bool manual;
}

class WindowsProxyController extends ChangeNotifier implements VpnController {
  WindowsProxyController({
    required this.rules,
    required this.subscriptions,
    this._gameRegion = '',
    this._nodePolicy = const NodePolicy(),
    this._silentStart = false,
    this._autoConnect = false,
    this._useTun = true,
    this.onPreferencesChanged,
    this.onRuleFailure,
    this.host = const WindowsHost(),
  }) {
    _confirmed = _capture();
    _activeSources = _sourceMap();
    _publicCdn = subscriptions.publicCdn;
    rules.addListener(_rulesChanged);
    subscriptions.addListener(_sourcesChanged);
    _idleSyncTimer = Timer.periodic(
      const Duration(minutes: 1),
      (_) => _syncWhileStopped(),
    );
    _nextIdleSync = DateTime.now().add(const Duration(minutes: 1));
  }

  final RulesController rules;
  final SubscriptionsController subscriptions;
  final VoidCallback? onPreferencesChanged;
  final VoidCallback? onRuleFailure;
  final WindowsHost host;
  final List<DiagnosticEvent> _events = [];
  List<DiagnosticEvent> get events => List.unmodifiable(_events);

  void _record(String message) {
    _events.insert(0, DiagnosticEvent(message));
    if (_events.length > 100) _events.removeLast();
  }

  void clearDiagnostics() {
    _events.clear();
    _snapshot = _snapshot.copyWith(suggestions: const []);
    _send({'action': 'clear_failures'});
    notifyListeners();
  }

  void _recordMeasurement(MeasurementSnapshot report) {
    switch (report.stage) {
      case MeasurementStage.done:
        _record(
          report.pending > 0
              ? '分批测速 · 已测 ${report.completed} / ${report.total} · 待测 ${report.pending}'
              : '测速完成 · 已测 ${report.completed} / ${report.total}',
        );
      case MeasurementStage.canceled:
        _record('测速已取消');
      case MeasurementStage.failed:
        _record('测速未完成');
      default:
        break;
    }
  }

  NodePolicy _nodePolicy;
  NodePolicy get nodePolicy => _nodePolicy;
  NodePolicy get savedNodePolicy => _confirmed.nodes;
  void updateNodePolicy(NodePolicy next) {
    if (_active && !_grouped) {
      _record('切换节点策略需重新连接');
      return;
    }
    _nodePolicy = next;
    _rulesChanged();
    notifyListeners();
  }

  String regionFor(ProxyGroup group) => switch (group) {
    ProxyGroup.proxy => _nodePolicy.proxy,
    ProxyGroup.game => _gameRegion,
    ProxyGroup.download => _nodePolicy.download,
  };
  void setRegion(ProxyGroup group, String region) {
    if (group == ProxyGroup.game) {
      setGameRegion(region);
      return;
    }
    updateNodePolicy(_nodePolicy.change(group: group, region: region));
  }

  void rotateNode() {
    final nodes = _snapshot.nodes;
    if (!_active || nodes.length < 2) return;
    final index = nodes.indexWhere((node) => node.id == _snapshot.node?.id);
    selectNode(nodes[(index + 1) % nodes.length]);
  }

  String _gameRegion;
  String get gameRegion => _gameRegion;
  late Map<String, String> _activeSources;
  late bool _publicCdn;
  Map<String, SourceSyncStatus> _sourceStatuses = const {};
  Map<String, SourceSyncStatus> get sourceStatuses => _sourceStatuses;

  Map<String, String> _sourceMap() => {
    for (final source in subscriptions.sources)
      if (source.enabled) source.id: source.subscriptionUrl,
  };

  void setGameRegion(String region) {
    if (region == _gameRegion) return;
    _gameRegion = region;
    _rulesChanged();
    notifyListeners();
  }

  MeasurementSnapshot _decodeReport(
    Map<String, dynamic> raw,
    MeasurementSnapshot previous,
  ) {
    final report = MeasurementSnapshot.decode(
      raw,
      previous.nodes,
      previousTests: previous.tests,
    );
    if (raw['source_status'] != null || report.stage == MeasurementStage.done) {
      final statuses =
          raw['source_status'] as Map<String, dynamic>? ?? const {};
      _sourceStatuses = Map.unmodifiable({
        for (final entry in statuses.entries)
          if (_activeSources.containsKey(entry.key))
            entry.key: SourceSyncStatus.fromJson(
              entry.value as Map<String, dynamic>,
            ),
      });
    }
    return report;
  }

  bool _disposed = false;
  bool _light = false;
  bool _sentLight = false;
  bool _hidden = false;
  VoidCallback? onTrayStatus;
  final _progress = ValueNotifier<int>(0);
  final _rates = ValueNotifier(const SessionRates());
  final _clock = Stopwatch();
  Map<String, DateTime> _temporary = const {};
  Map<String, DateTime> get temporary => _temporary;
  void temporaryRule(String host, {bool remove = false}) {
    if (_active && _grouped) {
      _send({
        'action': remove ? 'forget_temporary' : 'temporary',
        'host': host,
      });
    }
  }

  int get connectedSeconds => _rates.value.elapsed + _clock.elapsed.inSeconds;
  ValueListenable<SessionRates> get rates => _rates;
  Listenable get measurementProgress => _progress;

  void _notifyMeasurement(
    MeasurementSnapshot previous,
    MeasurementSnapshot next,
  ) {
    if (_disposed) return;
    if (previous.stage == next.stage &&
        next.busy &&
        identical(previous.nodes, next.nodes) &&
        identical(previous.tests, next.tests)) {
      if (!_hidden) _progress.value++;
      return;
    }
    notifyListeners();
  }

  Completer<bool>? _shutdown;
  bool get light => _light;
  int _details = 0;
  void watchMeasurements(bool enabled) {
    if (_disposed || (!enabled && _details == 0)) return;
    _details += enabled ? 1 : -1;
    if (_active && _grouped && (_details == 0 || _details == 1 && enabled)) {
      _send({'action': 'measurements', 'details': _details > 0});
    }
    if (enabled && !_grouped) {
      final task = _measurementTask;
      if (task == null) {
        unawaited(loadMeasurementHistory());
      } else {
        // The final summary can arrive just before the helper exits.
        unawaited(
          task.then((_) async {
            if (_details > 0 && !_grouped) await loadMeasurementHistory();
          }),
        );
      }
    }
    if (!enabled && _details == 0) releaseMeasurementDetails();
  }

  // The live service can resend a grouped report. Offline reports must have
  // been saved successfully before we drop the last copy of their details.
  void releaseMeasurementDetails() {
    if (_disposed || _details != 0) return;
    if (_grouped && _background.stage == MeasurementStage.done) {
      final shared = identical(_measurement, _background);
      _background = _background.withoutDetails();
      if (shared) _measurement = _background;
    }
    if (_measurement.historySaved) {
      _measurement = _measurement.withoutDetails();
    }
  }

  @override
  void notifyListeners() {
    if (_disposed) return;
    onTrayStatus?.call();
    if (!_hidden) super.notifyListeners();
  }

  void setVisibility({required bool hidden, required bool light}) {
    _hidden = hidden;
    if (_light != light) {
      _light = light;
      if (_grouped && _active) _send({'action': 'light', 'light': light});
    }
    notifyListeners();
  }

  Future<bool> shutdown() async {
    if (installing || _shutdown != null) return false;
    _desired = false;
    final pending = _shutdown = Completer<bool>();
    cancelMeasurement();
    if (!_stopping) _stop();
    final ok = await pending.future;
    _shutdown = null;
    return ok;
  }

  bool _useTun;
  bool _silentStart;
  bool _autoConnect;
  bool _launchHandled = false;
  bool _launchPending = false;

  bool get silentStart => _silentStart;
  bool get autoConnect => _autoConnect;

  void setSilentStart(bool value) {
    if (_silentStart == value) return;
    _silentStart = value;
    onPreferencesChanged?.call();
    notifyListeners();
  }

  void setAutoConnect(bool value) {
    if (_autoConnect == value) return;
    _autoConnect = value;
    onPreferencesChanged?.call();
    notifyListeners();
  }

  bool get canReleaseView =>
      !_disposed &&
      !_stopping &&
      !installing &&
      _shutdown == null &&
      !rulePending &&
      _sourceDeadline?.isActive != true &&
      _measurementTask == null &&
      !_inSessionInitialization &&
      !_readingMeasurementHistory &&
      _opening == null &&
      !_waitingSnapshot &&
      !_waitingHello &&
      (_active && _helper is ResidentLink ||
          !_desired && _helper == null && _snapshot.phase == VpnPhase.stopped);

  bool _waitingSnapshot = false;
  void resumeHost({
    required bool attached,
    required bool tun,
    required bool lost,
  }) {
    _launchHandled = true;
    if (lost) {
      _desired = true;
      _recover('engine');
      return;
    }
    if (!attached) return;
    _useTun = tun;
    _desired = true;
    _sentLight = _light;
    _setState(VpnPhase.connecting);
    unawaited(_start(++_generation, resume: true));
  }

  void startOnLaunch() {
    if (_disposed || _launchHandled) return;
    _launchHandled = true;
    if (_autoConnect && canChangeMode && _snapshot.phase == VpnPhase.stopped) {
      _launchPending = true;
      _desired = true;
      _begin();
    } else {
      _scheduleWarmup();
    }
  }

  Timer? _warmup;

  // Coalesce edits and allow the shell/tray to render before opening a helper.
  // When connecting, the session owns the first probe instead.
  void _scheduleWarmup() {
    _warmup?.cancel();
    if (!_launchHandled || _disposed || _desired || _activeSources.isEmpty) {
      return;
    }
    final revision = _measurementRevision;
    _warmup = Timer(const Duration(milliseconds: 400), () async {
      await _measurementTask;
      if (_disposed || revision != _measurementRevision || _desired) return;
      _syncWhileStopped(warmup: true);
    });
  }

  bool _grouped = false;
  bool _inSessionInitialization = false;
  bool _idleSyncRunning = false;
  late final Timer _idleSyncTimer;
  late DateTime _nextIdleSync;
  List<WindowsNodeGroup> _groups = const [];
  MeasurementSnapshot _background = const MeasurementSnapshot();
  Process? _measurementHelper;
  Future<void>? _measurementTask;
  bool _cancelMeasurement = false;
  bool _readingMeasurementHistory = false;
  int _measurementRevision = 0;
  MeasurementSnapshot _measurement = const MeasurementSnapshot();
  VpnSnapshot _snapshot = const VpnSnapshot(phase: VpnPhase.stopped);

  @override
  VpnSnapshot get snapshot => _snapshot;

  bool get useTun => _useTun;
  bool get stopping => _stopping;
  bool get recovering =>
      _desired &&
      !_stopping &&
      _attempt > 0 &&
      _snapshot.phase == VpnPhase.connecting;
  bool get grouped => _grouped;
  List<WindowsNodeGroup> get groups => _groups;
  MeasurementSnapshot get background => _background;
  bool get initializingInSession => _inSessionInitialization;

  MeasurementSnapshot get measurement => _measurement;

  bool get hasInitializedNodes =>
      _snapshot.node != null ||
      _snapshot.nodes.isNotEmpty ||
      _groups.any((group) => group.nodes.isNotEmpty) ||
      _background.nodes.isNotEmpty ||
      _measurement.nodes.isNotEmpty ||
      (_measurement.stage == MeasurementStage.done && _measurement.total > 0);

  bool get canInitialize =>
      !installing &&
      (_measurementTask == null || _idleSyncRunning) &&
      !_cancelMeasurement &&
      !_inSessionInitialization &&
      _snapshot.phase != VpnPhase.connecting;

  bool get cancelingMeasurement => _cancelMeasurement;

  List<Map<String, Object>> _enabledSources() => [
    for (final source in subscriptions.sources)
      if (source.enabled)
        {
          'id': source.id,
          'url': source.subscriptionUrl,
          if (!source.isManual && !subscriptions.publicCdn) 'no_cdn': true,
        },
  ];

  void initializeNodes() {
    if (!canInitialize || _disposed) return;
    _warmup?.cancel();
    if (_idleSyncRunning) {
      cancelMeasurement();
      unawaited(_measurementTask!.then((_) => initializeNodes()));
      return;
    }
    if (_grouped) {
      _inSessionInitialization = true;
      _cancelMeasurement = false;
      _background = MeasurementSnapshot(
        stage: MeasurementStage.subscriptions,
        nodes: _background.nodes,
      );
      _send({'action': 'initialize'});
      notifyListeners();
      return;
    }
    _measurementRevision++;
    _cancelMeasurement = false;
    _measurement = MeasurementSnapshot(
      stage: MeasurementStage.subscriptions,
      nodes: _measurement.nodes,
    );
    _measurementTask = _runMeasurement(_enabledSources()).whenComplete(() {
      _measurementTask = null;
      _cancelMeasurement = false;
      if (!_disposed) notifyListeners();
    });
    notifyListeners();
  }

  Future<void> loadMeasurementHistory({bool forRegions = false}) async {
    // A grouped service sends only totals when the nodes page is closed.
    // After disconnecting, the encrypted report is the only detail source.
    final summaryOnly =
        !_grouped &&
        _measurement.stage == MeasurementStage.done &&
        _measurement.total > 0 &&
        _measurement.nodes.isEmpty;
    if (_disposed ||
        _readingMeasurementHistory ||
        _measurementTask != null ||
        (_measurement.stage != MeasurementStage.idle && !summaryOnly)) {
      return;
    }
    _readingMeasurementHistory = true;
    final revision = _measurementRevision;
    final sources = _enabledSources();
    try {
      if (sources.isEmpty) return;
      final process = await host.openMeasurement();
      unawaited(process.stderr.drain<void>());
      final output = process.stdout.transform(utf8.decoder).join();
      process.stdin.writeln(
        jsonEncode({'action': 'measurement_history', 'sources': sources}),
      );
      await process.stdin.close();
      final response = await output;
      if (await process.exitCode != 0 ||
          _disposed ||
          revision != _measurementRevision ||
          response.isEmpty) {
        return;
      }
      final raw = await decodeWindowsEvent(response);
      if (_disposed ||
          revision != _measurementRevision ||
          _measurementTask != null) {
        return;
      }
      if (summaryOnly && raw['stage'] != 'done') return;
      _measurement = _decodeReport(raw, const MeasurementSnapshot());
      if (!forRegions) releaseMeasurementDetails();
      notifyListeners();
    } on Object {
      // History is optional. Initialization still works with an empty page.
    } finally {
      _readingMeasurementHistory = false;
    }
  }

  void _syncWhileStopped({bool warmup = false}) {
    if (_disposed ||
        _desired ||
        _shutdown != null ||
        installing ||
        (_snapshot.phase != VpnPhase.stopped &&
            !(warmup && _snapshot.phase == VpnPhase.failed)) ||
        _measurementTask != null ||
        _inSessionInitialization ||
        (!warmup &&
            (_light || !_useTun || DateTime.now().isBefore(_nextIdleSync)))) {
      return;
    }
    final sources = _enabledSources();
    if (sources.isEmpty) return;
    _idleSyncRunning = true;
    _measurementRevision++;
    _measurementTask = _runMeasurement(sources, idle: true, warmup: warmup)
        .whenComplete(() {
          _idleSyncRunning = false;
          _measurementTask = null;
          _cancelMeasurement = false;
          if (!_disposed) notifyListeners();
        });
    notifyListeners();
  }

  Future<void> _runMeasurement(
    List<Map<String, Object>> sources, {
    bool idle = false,
    bool warmup = false,
  }) async {
    Process? process;
    var idleDelay = const Duration(minutes: 3);
    try {
      process = await host.openMeasurement();
      _measurementHelper = process;
      unawaited(process.stderr.drain<void>());
      unawaited(process.stdin.done.then<void>((_) {}, onError: (Object _) {}));
      if (_disposed || _cancelMeasurement) {
        await process.stdin.close();
      } else {
        process.stdin.writeln(
          jsonEncode({
            'action': warmup
                ? 'warmup'
                : idle
                ? 'idle_sync'
                : 'initialize',
            ..._routingRules(),
            'sources': sources,
          }),
        );
      }
      await for (final line
          in process.stdout
              .transform(utf8.decoder)
              .transform(const LineSplitter())) {
        if (_disposed || _cancelMeasurement) continue;
        final raw = await decodeWindowsEvent(line);
        if (_disposed || _cancelMeasurement) continue;
        final queued =
            (raw['pending'] as int? ?? 0) > 0 ||
            (idle &&
                raw['stage'] == 'done' &&
                raw['pending'] == null &&
                (raw['nodes'] as List?)?.any(
                      (node) => node is NodeMeasurement
                          ? node.status == 'queued'
                          : node['status'] == 'queued',
                    ) ==
                    true);
        if (_details == 0 && raw['history_saved'] == true) {
          raw.remove('nodes');
        }
        final next = _decodeReport(raw, _measurement);
        if (idle && next.stage == MeasurementStage.idle) continue;
        if (idle && next.stage == MeasurementStage.done) {
          idleDelay = Duration(
            minutes: queued
                ? 1
                : next.message != null
                ? 3
                : 8,
          );
        }
        final previous = _measurement;
        _measurement = next;
        _recordMeasurement(next);
        _notifyMeasurement(previous, next);
      }
      if (_cancelMeasurement && (!idle || _measurement.busy)) {
        _measurement = MeasurementSnapshot(
          stage: MeasurementStage.canceled,
          nodes: _measurement.nodes,
        );
      } else if (_measurement.busy) {
        _measurementFailed();
      }
    } on Object {
      if (!_disposed && (!idle || _measurement.busy)) {
        if (_cancelMeasurement) {
          _measurement = MeasurementSnapshot(
            stage: MeasurementStage.canceled,
            nodes: _measurement.nodes,
          );
        } else {
          _measurementFailed();
        }
      }
    } finally {
      if (idle) {
        if (!_cancelMeasurement) _nextIdleSync = DateTime.now().add(idleDelay);
      }
      _measurementHelper = null;
      if (process != null) {
        try {
          await process.stdin.close();
        } on Exception {
          // The helper may have exited before its input was closed.
        }
        await process.exitCode;
      }
    }
  }

  void _measurementFailed() {
    _measurement = MeasurementSnapshot(
      stage: MeasurementStage.failed,
      message: '测速助手已退出，请重试',
      nodes: _measurement.nodes,
    );
  }

  void cancelMeasurement() {
    _warmup?.cancel();
    if (_inSessionInitialization) {
      if (_cancelMeasurement) return;
      _cancelMeasurement = true;
      _send({'action': 'cancel'});
      if (!_disposed) notifyListeners();
      return;
    }
    if (_measurementTask == null || _cancelMeasurement) return;
    _cancelMeasurement = true;
    final process = _measurementHelper;
    if (process != null) {
      unawaited(
        process.stdin.close().then<void>((_) {}, onError: (Object _) {}),
      );
    }
    if (!_disposed) notifyListeners();
  }

  ServiceInfo _service = const ServiceInfo(ServiceHealth.unknown);
  ServiceInfo get service => _service;
  bool _restoringBackup = false;
  bool get installing =>
      _restoringBackup || _service.health == ServiceHealth.installing;
  bool get canRestore =>
      canChangeMode &&
      !rulePending &&
      _measurementTask == null &&
      _shutdown == null;
  Future<bool> restoreSettings({
    required List<ProxyDomainRule> restored,
    required String region,
    required Future<bool> Function() save,
    required VoidCallback apply,
  }) async {
    if (!canRestore) return false;
    _restoringBackup = true;
    notifyListeners();
    try {
      if (!await save() || _disposed) return false;
      _restoring = true;
      _gameRegion = region;
      rules.restoreRules(restored);
      _confirmed = _capture();
      apply();
      _record('已恢复加密备份');
      return true;
    } finally {
      _restoring = false;
      _restoringBackup = false;
      notifyListeners();
    }
  }

  bool get canChangeMode =>
      !_desired &&
      !_stopping &&
      _opening == null &&
      !installing &&
      (_snapshot.phase == VpnPhase.stopped ||
          _snapshot.phase == VpnPhase.failed);
  bool get canInstall =>
      canChangeMode &&
      (_measurementTask == null || _idleSyncRunning) &&
      _check == null &&
      {
        ServiceHealth.upgrade,
        ServiceHealth.missing,
        ServiceHealth.stopped,
      }.contains(_service.health);
  Future<void>? _check;

  Future<void> checkService() async {
    if (!canChangeMode || _check != null) return;
    _check = _probeService();
    await _check;
    _check = null;
    if (!_disposed) notifyListeners();
  }

  Future<void> _probeService() async {
    _service = const ServiceInfo(ServiceHealth.checking);
    notifyListeners();
    try {
      _service = await host.check();
    } on Object {
      _service = const ServiceInfo(ServiceHealth.unavailable);
    }
  }

  Future<bool> installService() async {
    if (!canInstall) return false;
    _service = const ServiceInfo(ServiceHealth.installing);
    notifyListeners();
    cancelMeasurement();
    await _measurementTask;
    if (_disposed) return false;
    var installed = false;
    try {
      installed = await host.install();
    } on Object {
      installed = false;
    }
    if (_disposed) return false;
    try {
      _service = await host.check();
    } on Object {
      _service = const ServiceInfo(ServiceHealth.unavailable);
    }
    if (_disposed) return false;
    final ok = installed && service.health == ServiceHealth.ready;
    _record(ok ? '后台服务已更新并通过握手' : '安装未完成或服务尚未就绪');
    notifyListeners();
    return ok;
  }

  void setUseTun(bool enabled) {
    if (!canChangeMode || enabled == _useTun) return;
    if (_idleSyncRunning) cancelMeasurement();
    _useTun = enabled;
    onPreferencesChanged?.call();
    _setState(VpnPhase.stopped);
  }

  WindowsLink? _helper;
  Future<WindowsLink>? _opening;
  bool _desired = false;
  bool _stopping = false;
  bool _waitingHello = false;
  int _generation = 0;
  Timer? _retry, _stable, _deadline;
  int _attempt = 0;
  static const _delays = [1, 3, 8, 20, 45];

  void _detach() {
    _sourceDeadline?.cancel();
    _sourceVersion = 0;
    _generation++;
    _retry?.cancel();
    _stable?.cancel();
    _deadline?.cancel();
    _waitingHello = false;
    _waitingSnapshot = false;
    final link = _helper;
    _helper = null;
    link?.close();
  }

  void _fail(String message) {
    final prepareNodes = _launchPending;
    _launchPending = false;
    _record('连接中断 · 请在本机诊断检查服务、订阅和网络');
    _detach();
    _desired = false;
    _stopping = false;
    _rollback();
    _setState(VpnPhase.failed, message: message);
    if (prepareNodes) _scheduleWarmup();
    _shutdown?.complete(false);
  }

  @override
  void toggle() {
    if (_disposed || installing || _shutdown != null) return;
    if (_stopping) {
      _desired = false;
      return;
    }
    if (_desired) {
      _desired = false;
      _stop();
    } else {
      _attempt = 0;
      _desired = true;
      _begin();
    }
  }

  void _stop() {
    _launchPending = false;
    _sourceDeadline?.cancel();
    _retry?.cancel();
    _stable?.cancel();
    if (_helper == null || _waitingHello) {
      _stopped();
      return;
    }
    _stopping = true;
    _setState(VpnPhase.connecting, message: '正在停止连接');
    _armDeadline();
    _send({'action': 'stop'});
  }

  void _stopped() {
    _detach();
    _stopping = false;
    _discardFlight();
    if (_desired) {
      _begin();
      return;
    }
    _setState(VpnPhase.stopped);
    _shutdown?.complete(true);
    _flushRules();
  }

  void _armDeadline() {
    _deadline?.cancel();
    _deadline = Timer(
      const Duration(seconds: 30),
      () => _fail('后台服务未及时确认，请检查网络状态'),
    );
  }

  void _begin() {
    _setState(VpnPhase.connecting, message: _attempt == 0 ? null : '正在重新建立连接');
    unawaited(_start(++_generation));
  }

  Future<void> _start(int generation, {bool resume = false}) async {
    cancelMeasurement();
    await _measurementTask;
    await _check;
    // Let a cancelled launch close its own pipe before starting a new one.
    if (_opening case final previous?) {
      try {
        await previous;
      } on Object {
        // The old launch reports its own failure.
      }
    }
    if (_disposed || generation != _generation) return;
    try {
      final opening = _opening = resume
          ? host.attach(_useTun)
          : host.open(_useTun);
      final link = await opening;
      if (_opening == opening) _opening = null;
      if (_disposed || generation != _generation) {
        link.close();
        if (!_disposed) notifyListeners();
        return;
      }
      _helper = link;
      _waitingHello = !resume;
      _waitingSnapshot = resume;
      _armDeadline();
      link.states
          .asyncMap(decodeWindowsEvent)
          .listen(
            (event) {
              if (_disposed || link != _helper) return;
              try {
                _readState(event);
              } on Object {
                _fail('后台响应无效，请检查服务版本');
              }
            },
            onError: (Object _) {
              if (link == _helper) _fail('无法读取后台状态');
            },
            onDone: () {
              if (link == _helper) {
                if (link is ResidentLink &&
                    _desired &&
                    !_stopping &&
                    !_waitingHello) {
                  _recover('engine');
                } else {
                  _fail('后台通信已中断，请检查服务状态');
                }
              }
            },
          );
      if (resume) _send({'action': 'snapshot', 'light': _light});
    } on Object {
      _opening = null;
      if (!_disposed && generation == _generation) {
        if (resume) {
          _recover('engine');
        } else {
          _fail('无法启动 Windows 后台程序');
        }
      }
    }
  }

  void _recover(String reason, {bool confirmed = false}) {
    _detach();
    _discardFlight();
    if (!_desired) {
      _stopped();
      return;
    }
    if (_attempt >= _delays.length) {
      _fail('多次恢复失败，已停止重试。请检查网络后重新开启');
      return;
    }
    // Only the service's explicit retry frame confirms the old TUN has been
    // released. The service still checks for a stable uplink on reconnect.
    final fast = _useTun && confirmed && _attempt == 0;
    final seconds = _delays[_attempt++];
    final delay = fast
        ? const Duration(milliseconds: 100)
        : Duration(seconds: seconds);
    final cause = switch (reason) {
      'resume' => '系统已唤醒',
      'network' => '网络发生变化',
      'service' => '等待 TUN 服务就绪',
      _ => '代理内核退出',
    };
    _record('$cause · 第 $_attempt 次恢复');
    _setState(
      VpnPhase.connecting,
      message: fast ? '$cause，正在重新连接' : '$cause，$seconds 秒后重新连接',
    );
    final generation = _generation;
    _retry = Timer(delay, () {
      if (!_disposed && generation == _generation && _desired) _begin();
    });
  }

  @override
  void selectNode(ProxyNode node) {
    if ((_snapshot.phase == VpnPhase.running ||
            _snapshot.phase == VpnPhase.noNodes) &&
        node.id != null) {
      _send({'action': 'select', 'node_id': node.id});
    }
  }

  void selectGroupNode(ProxyGroup group, ProxyNode node) {
    if (_grouped && node.id != null) {
      _send({'action': 'select', 'group': group.name, 'node_id': node.id});
    }
  }

  void selectGroupAutomatically(ProxyGroup group) {
    if (_grouped) _send({'action': 'auto', 'group': group.name});
  }

  @override
  void proxyDomain(DomainSuggestion suggestion) {
    rules.addUserRule(suggestion.host);
  }

  Map<String, Object?> _routingRules({_Policy? policy, bool all = false}) {
    final enabled = (policy?.rules ?? savedRules).where((rule) => rule.enabled);
    return {
      'game_region': policy?.region ?? savedRegion,
      'node_policy': (policy?.nodes ?? savedNodePolicy).encode(),
      'rules': [
        for (final rule in enabled)
          if (rule.group == ProxyGroup.proxy && rule.process == null)
            {'domain': rule.domain, 'kind': rule.wireKind},
      ],
      if (_useTun || all)
        'group_rules': [
          for (final kind in [RuleKind.user, RuleKind.builtin])
            for (final rule in enabled)
              if (rule.kind == kind)
                {
                  'domain': rule.domain,
                  'kind': rule.wireKind,
                  'group': rule.group.name,
                  'process': ?rule.process,
                  if (rule.transport != RuleTransport.any)
                    'network': rule.transport.name,
                  'port': ?rule.port,
                },
        ],
    };
  }

  late _Policy _confirmed;
  _Policy? _flight;
  Timer? _ruleTimeout;
  int _revision = 0;
  bool _restoring = false;
  bool _validating = false;
  List<ProxyDomainRule> get savedRules => _confirmed.rules;
  String get savedRegion => _confirmed.region;
  bool get rulePending => _revision != _confirmed.revision;
  _Policy _capture() => (
    rules: rules.rules,
    region: _gameRegion,
    nodes: _nodePolicy,
    revision: _revision,
  );
  bool get _active =>
      _snapshot.phase == VpnPhase.running ||
      _snapshot.phase == VpnPhase.noNodes;

  void _rulesChanged() {
    if (_restoring || _disposed) return;
    _revision++;
    _flushRules();
  }

  void _discardFlight() {
    _ruleTimeout?.cancel();
    _flight = null;
    _validating = false;
  }

  void _rollback() {
    _discardFlight();
    if (!rulePending) return;
    _nodePolicy = _confirmed.nodes;
    _gameRegion = _confirmed.region;
    _confirmed = (
      rules: _confirmed.rules,
      region: _confirmed.region,
      nodes: _confirmed.nodes,
      revision: _revision,
    );
    _restoring = true;
    try {
      rules.restoreRules(_confirmed.rules);
    } finally {
      _restoring = false;
    }
    _record('已恢复最后确认的规则');
    onRuleFailure?.call();
  }

  void _flushRules() {
    if (_disposed ||
        !rulePending ||
        _flight != null ||
        _snapshot.phase == VpnPhase.connecting) {
      return;
    }
    final draft = _capture();
    _flight = draft;
    if (_active) {
      _ruleTimeout = Timer(
        const Duration(seconds: 20),
        () => _fail('未收到规则确认，已关闭连接'),
      );
      _send({
        'action': 'rules',
        'revision': draft.revision,
        ..._routingRules(policy: draft),
      });
    } else {
      _validating = true;
      unawaited(_validate(draft));
    }
  }

  Future<void> _validate(_Policy draft) async {
    var valid = false;
    try {
      valid = await host
          .validate(_routingRules(policy: draft, all: true))
          .timeout(const Duration(seconds: 8));
    } on Object {
      valid = false;
    }
    if (_disposed || !_validating || _flight?.revision != draft.revision) {
      return;
    }
    if (_desired || _active) {
      _discardFlight();
      _flushRules();
      return;
    }
    _ack(draft.revision, valid);
  }

  void _ack(int revision, bool applied) {
    final pending = _flight;
    if (pending == null || pending.revision != revision) return;
    _discardFlight();
    if (applied) {
      _confirmed = pending;
      onPreferencesChanged?.call();
    } else if (_revision == revision) {
      _rollback();
    }
    _flushRules();
    if (!_disposed) notifyListeners();
  }

  Timer? _sourceDeadline;
  int _sourceVersion = 0;
  void _sourcesChanged() {
    final enabled = _sourceMap();
    final deliveryChanged = _publicCdn != subscriptions.publicCdn;
    _publicCdn = subscriptions.publicCdn;
    if (mapEquals(enabled, _activeSources) &&
        (!deliveryChanged ||
            !subscriptions.sources.any((s) => !s.isManual && s.enabled))) {
      return;
    }
    final keep = enabled.keys
        .where((id) => enabled[id] == _activeSources[id])
        .toSet();
    _activeSources = enabled;
    _sourceStatuses = Map.unmodifiable({
      for (final id in keep) id: ?_sourceStatuses[id],
    });
    _measurementRevision++;
    _nextIdleSync = DateTime.now().add(const Duration(minutes: 1));
    cancelMeasurement();
    _measurement = _measurement.retainSources(keep);
    _background = _background.retainSources(keep);
    _scheduleWarmup();
    notifyListeners();
    if (_desired && !_stopping && _helper != null && !_waitingHello) {
      if (_active && _grouped) {
        _sourceDeadline?.cancel();
        _sourceDeadline = Timer(
          const Duration(seconds: 20),
          () => _fail('订阅变更未确认，已关闭连接'),
        );
        _inSessionInitialization = false;
        _cancelMeasurement = false;
        _send({
          'action': 'sources',
          'revision': ++_sourceVersion,
          'sources': _enabledSources(),
        });
      } else {
        _stop();
      }
    }
  }

  void _send(Map<String, Object?> command) {
    if (_disposed) return;
    try {
      _helper?.send(jsonEncode(command));
    } on Object {
      _fail('无法发送后台指令');
    }
  }

  void _readState(Map<String, dynamic> state) {
    if (_waitingSnapshot) {
      if (state['resumed'] != true) return;
      _waitingSnapshot = false;
      _sourceVersion = state['source_revision'] as int? ?? 0;
      if (_useTun) _service = ServiceInfo.decode(state['service']);
      _record('已恢复后台会话');
    }
    if (_waitingHello) {
      _deadline?.cancel();
      _waitingHello = false;
      if (_useTun) {
        _service = ServiceInfo.decode(state['service']);
        // On sign-in the desktop can start before the service accepts pipes.
        if (_launchPending &&
            _attempt < _delays.length &&
            (_service.health == ServiceHealth.unavailable ||
                _service.health == ServiceHealth.stopped)) {
          _recover('service');
          return;
        }
        if (_service.health != ServiceHealth.ready) {
          _fail('请前往设置检查 TUN 服务 · ${_service.label}');
          return;
        }
      }
      if (state['state'] != 'stopped') {
        _fail('后台未能准备就绪，请检查服务状态');
        return;
      }
      if (_useTun) _armDeadline();
      _sentLight = _light;
      _send({
        'action': 'start',
        'delta': true,
        'progress_delta': true,
        ..._routingRules(policy: _confirmed),
        'quick_start': true,
        if (_light) 'light': true,
        if (_attempt > 0) 'recovering': true,
        'sources': _enabledSources(),
      });
      return;
    }
    if (_stopping) {
      if (state['state'] == 'stopped') {
        _stopped();
      } else if (state['state'] == 'failed' && state['retry'] == null) {
        _fail(state['message'] as String? ?? '无法确认连接已关闭');
      }
      return;
    }
    if (state['state'] == 'failed') {
      final reason = state['retry'];
      if (reason == 'network' || reason == 'engine' || reason == 'resume') {
        _recover(reason as String, confirmed: true);
      } else {
        _fail(state['message'] as String? ?? '后台服务启动失败');
      }
      return;
    }
    if (state['state'] == 'stopped') {
      _desired = false;
      _stopped();
      return;
    }
    if (state['state'] == 'connecting') {
      if (_useTun) _armDeadline();
      _setState(VpnPhase.connecting, message: state['message'] as String?);
      return;
    }
    if (state['state'] != 'running' && state['state'] != 'direct') {
      _fail('无法识别后台状态');
      return;
    }
    _deadline?.cancel();
    if (_useTun && (state['tunnel'] != true || state['grouped'] != true)) {
      _fail('服务未确认 TUN 分组接管，请检查版本');
      return;
    }
    if (_sourceVersion > 0 && state['source_revision'] != _sourceVersion) {
      if (state['rule_ack'] case final Map<String, dynamic> ack) {
        _ack(ack['revision'] as int, ack['applied'] == true);
      }
      return;
    }
    _sourceDeadline?.cancel();
    _launchPending = false;
    if (state['rates'] case final Map<String, dynamic> frame) {
      if (_active || state['resumed'] == true) {
        _clock
          ..reset()
          ..start();
        _rates.value = SessionRates.decode(frame);
      }
      if (state['resumed'] != true) return;
    }
    if (state['progress_only'] == true) {
      if (!_active || !_grouped) return;
      final raw = state['background'] as Map<String, dynamic>;
      final previous = _background;
      _background = _decodeReport(raw, previous);
      _notifyMeasurement(previous, _background);
      return;
    }
    if (!_active) {
      if (state['grouped'] == true && _details > 0) {
        _send({'action': 'measurements', 'details': true});
      }
      if (state['grouped'] == true && _sentLight != _light) {
        _send({'action': 'light', 'light': _light});
      }
      _stable?.cancel();
      _stable = Timer(const Duration(minutes: 1), () {
        _attempt = 0;
      });
    }
    final phase = state['state'] == 'running'
        ? VpnPhase.running
        : VpnPhase.noNodes;
    final message = state['message'] as String?;
    final selected = state['node'] as Map<String, dynamic>?;
    final previousGroups = _groups;
    _temporary = Map.unmodifiable({
      for (final item in state['temporary'] as List? ?? const [])
        item['host'] as String: DateTime.parse(item['until'] as String)
            .toLocal(),
    });
    final reuse = state['reuse_nodes'] == true;
    _grouped = state['grouped'] == true;
    _groups = List.unmodifiable([
      for (final raw in state['groups'] as List? ?? const [])
        WindowsNodeGroup(
          ProxyGroup.values.byName(raw['group'] as String),
          raw['node'] is Map<String, dynamic>
              ? _node(
                  raw['node'] as Map<String, dynamic>,
                  manual: raw['manual'] == true,
                )
              : null,
          reuse
              ? previousGroups
                    .firstWhere((g) => g.group.name == raw['group'])
                    .nodes
              : List.unmodifiable([
                  for (final node in raw['nodes'] as List? ?? const [])
                    _node(node as Map<String, dynamic>),
                ]),
          raw['manual'] == true,
        ),
    ]);
    if (state['background'] case final Map<String, dynamic> raw) {
      final priorStage = _background.stage;
      _background = _decodeReport(raw, _background);
      if (priorStage != _background.stage) _recordMeasurement(_background);
      if (_background.stage == MeasurementStage.done) {
        _measurementRevision++;
        _measurement = _background;
      }
      if (raw['initialization'] == true && !_background.busy) {
        _inSessionInitialization = false;
        _cancelMeasurement = false;
      }
    } else if (!_grouped) {
      _background = const MeasurementSnapshot();
      _inSessionInitialization = false;
      if (_measurementTask == null) _cancelMeasurement = false;
    }
    for (final group in _groups) {
      for (final old in previousGroups) {
        if (old.group == group.group && old.node?.id != group.node?.id) {
          _record(
            '${group.group.label} · ${group.node == null
                ? '回落直连'
                : group.manual
                ? '手动切换'
                : '自动切换'}',
          );
        }
      }
    }
    _setState(
      phase,
      message: message,
      node: selected == null
          ? null
          : _node(selected, manual: state['manual'] == true),
      nodes: _grouped && _groups.isNotEmpty
          ? _groups.first.nodes
          : reuse
          ? _snapshot.nodes
          : [
              for (final candidate in state['nodes'] as List? ?? const [])
                _node(candidate as Map<String, dynamic>),
            ],
      suggestions: [
        for (final failure in (state['failures'] as List? ?? const []))
          if ((failure['count'] as int? ?? 0) >= 2)
            DomainSuggestion(
              host: failure['host'] as String,
              failureStage: '直连失败 · ${failure['count']} 次',
            ),
      ],
    );
    if (state['rule_ack'] case final Map<String, dynamic> ack) {
      _ack(ack['revision'] as int, ack['applied'] == true);
    }
    _flushRules();
  }

  ProxyNode _node(Map<String, dynamic> node, {bool manual = false}) =>
      ProxyNode(
        id: node['id'] as String,
        name: node['name'] as String,
        country: node['country'] as String? ?? '地区未知',
        area: node['city'] as String?,
        latencyMs: node['latency_ms'] as int,
        selectionKind: manual
            ? NodeSelectionKind.manual
            : NodeSelectionKind.automatic,
      );

  void _setState(
    VpnPhase phase, {
    String? message,
    ProxyNode? node,
    List<ProxyNode> nodes = const [],
    List<DomainSuggestion> suggestions = const [],
  }) {
    if (_disposed) return;
    if (phase == VpnPhase.running || phase == VpnPhase.noNodes) {
      _clock.start();
    } else {
      _clock
        ..stop()
        ..reset();
      _rates.value = const SessionRates();
      _temporary = const {};
    }
    if (phase != _snapshot.phase) {
      _record(switch (phase) {
        VpnPhase.connecting => _stopping ? '正在停止连接' : '正在启用连接',
        VpnPhase.running => _useTun ? 'TUN 已启用' : '系统代理已启用',
        VpnPhase.noNodes => '全部直连',
        VpnPhase.stopped => '已停用连接',
        VpnPhase.failed => '连接失败或已中断',
        VpnPhase.preview => '本地预览',
      });
    }
    if (phase == VpnPhase.stopped ||
        phase == VpnPhase.failed ||
        phase == VpnPhase.connecting) {
      _groups = const [];
      _grouped = false;
      _background = const MeasurementSnapshot();
      _inSessionInitialization = false;
      if (_measurementTask == null) _cancelMeasurement = false;
    }
    _snapshot = VpnSnapshot(
      phase: phase,
      message: message,
      node: node,
      nodes: nodes,
      suggestions: suggestions,
    );
    notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    _idleSyncTimer.cancel();
    _progress.dispose();
    _rates.dispose();
    cancelMeasurement();
    rules.removeListener(_rulesChanged);
    subscriptions.removeListener(_sourcesChanged);
    _discardFlight();
    _detach();
    super.dispose();
  }
}
