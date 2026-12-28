import 'dart:async';
import 'dart:convert';

import 'package:flutter/foundation.dart';

import '../../rules/application/rules_controller.dart';
import '../../rules/domain/proxy_domain_rule.dart';
import '../../subscriptions/application/subscriptions_controller.dart';
import '../../subscriptions/domain/source_sync_status.dart';
import '../domain/vpn_snapshot.dart';
import 'native_vpn_transport.dart';
import 'vpn_controller.dart';

class NativeVpnController extends ChangeNotifier implements VpnController {
  NativeVpnController({
    required this.rules,
    required this.subscriptions,
    required this.host,
    this.desktopTun,
    bool autoConnect = false,
  }) {
    _sources = _enabledSources();
    rules.addListener(_rulesChanged);
    subscriptions.addListener(_sourcesChanged);
    _events = host.events.listen(
      _receive,
      onError: (Object _) {
        if (_snapshot.phase != VpnPhase.stopped &&
            _snapshot.phase != VpnPhase.failed) {
          _failure();
        }
      },
    );
    if (host.pollsStatus) {
      unawaited(_send(null, startIfStopped: autoConnect));
    }
  }

  final RulesController rules;
  final SubscriptionsController subscriptions;
  final NativeVpnTransport host;
  final bool Function()? desktopTun;

  bool _confirmed(Map<String, dynamic> state) {
    if (desktopTun?.call() == false) {
      return state['system_proxy'] == true && state['tunnel'] == false;
    }
    return state['tunnel'] == true && state['system_proxy'] != true;
  }

  late final StreamSubscription<String> _events;
  late Map<String, String> _sources;
  Map<String, SourceSyncStatus> _sourceStatuses = const {};
  Map<String, SourceSyncStatus> get sourceStatuses => _sourceStatuses;
  Timer? _poll;
  String? _nodeVersion;
  String? _lastSummary;
  int _nodeCount = 0;
  bool _loading = false;
  bool _pageError = false;
  bool get pageError => _pageError;
  bool get loadingNodes => _loading;
  int get nodeCount =>
      _nodeVersion == null ? snapshot.nodes.length : _nodeCount;
  bool _replacePage = false;
  bool get needsFirstPage => _replacePage || snapshot.nodes.isEmpty;
  bool get hasMoreNodes =>
      _active && (_replacePage || nodeCount > snapshot.nodes.length);
  String? _progress;
  String? get progress => _progress;

  Future<void> loadNextPage() async {
    if (_disposed || !hasMoreNodes || _loading) return;
    final version = _nodeVersion;
    final previous = snapshot.nodes;
    final replace = _replacePage;
    final loaded = <ProxyNode>[if (!replace) ...previous];
    // Keep every visible page until its replacement is ready. Do not publish
    // partial pages or mix two versions when a new scan overtakes the read.
    final target = replace
        ? previous.length.clamp(1, _nodeCount)
        : previous.length + 1;
    _loading = true;
    _pageError = false;
    notifyListeners();
    try {
      while (loaded.length < target) {
        final offset = loaded.length;
        final response = await host
            .command(
              jsonEncode({
                'action': 'nodes',
                'nodes_version': version,
                'offset': offset,
              }),
            )
            .timeout(const Duration(seconds: 12));
        if (_disposed ||
            version != _nodeVersion ||
            !_active ||
            _stopping ||
            !identical(previous, snapshot.nodes)) {
          return;
        }
        final page = jsonDecode(response!) as Map<String, dynamic>;
        if (page['nodes_version'] != version ||
            page['offset'] != offset ||
            !_confirmed(page) ||
            page['node_count'] != _nodeCount) {
          throw const FormatException();
        }
        final items = page['nodes'] as List;
        if (items.isEmpty ||
            items.length > 128 ||
            offset + items.length > _nodeCount) {
          throw const FormatException();
        }
        loaded.addAll(items.map((row) => _node(row as Map<String, dynamic>)));
      }
      _replacePage = false;
      _snapshot = snapshot.copyWith(nodes: List.unmodifiable(loaded));
    } on Object {
      if (!_disposed && version == _nodeVersion) _pageError = true;
    } finally {
      _loading = false;
      if (!_disposed) notifyListeners();
    }
  }

  int _revision = 0;
  bool _disposed = false;
  bool _stopping = false;
  bool _restart = false;
  bool _rulesPending = false;
  VpnSnapshot _snapshot = const VpnSnapshot(phase: VpnPhase.stopped);

  @override
  VpnSnapshot get snapshot => _snapshot;
  bool get stopping => _stopping;
  bool _measuring = false;
  bool get measuring => _active && _measuring;
  bool get canMeasure => host.supportsMeasurement && _active;

  void toggleMeasurement() {
    if (!canMeasure) return;
    unawaited(
      _send({
        'action': measuring ? 'cancel' : 'initialize',
        if (!measuring && !subscriptions.publicCdn) 'no_cdn': true,
      }),
    );
  }

  bool get _active =>
      snapshot.phase == VpnPhase.running || snapshot.phase == VpnPhase.noNodes;

  Map<String, String> _enabledSources() => {
    for (final source in subscriptions.sources)
      if (source.enabled) source.id: source.subscriptionUrl,
  };

  List<Map<String, String>> _routingRules() => [
    for (final rule in rules.rules)
      if (rule.enabled &&
          rule.process == null &&
          rule.group == ProxyGroup.proxy)
        {'domain': rule.domain, 'kind': rule.wireKind},
  ];

  @override
  void toggle() {
    if (_stopping) {
      _restart = false;
      return;
    }
    if (_active || snapshot.phase == VpnPhase.connecting) {
      _stop();
    } else {
      _start();
    }
  }

  void _start() {
    _rulesPending = false;
    _publish(const VpnSnapshot(phase: VpnPhase.connecting));
    unawaited(
      _send({
        'action': 'start',
        if (!subscriptions.publicCdn) 'no_cdn': true,
        if (desktopTun case final useTun?) 'mode': useTun() ? 'tun' : 'proxy',
        'sources': [
          for (final entry in _sources.entries)
            {'id': entry.key, 'url': entry.value},
        ],
        'rules': _routingRules(),
      }),
    );
  }

  void _stop() {
    _stopping = true;
    _publish(
      const VpnSnapshot(phase: VpnPhase.connecting, message: '正在关闭 VPN'),
    );
    unawaited(_send({'action': 'stop'}));
  }

  Future<bool> revoke() async {
    if (_disposed || _stopping) return false;
    _stopping = true;
    _restart = false;
    _publish(const VpnSnapshot(phase: VpnPhase.connecting));
    await _send({'action': 'revoke'});
    return !_disposed && snapshot.phase == VpnPhase.stopped;
  }

  void _sourcesChanged() {
    final sources = _enabledSources();
    if (mapEquals(sources, _sources)) return;
    _sources = sources;
    _sourceStatuses = const {};
    if (!_stopping && (_active || snapshot.phase == VpnPhase.connecting)) {
      _restart = true;
      _stop();
    }
  }

  void _rulesChanged() {
    if (_stopping) return;
    _rulesPending = snapshot.phase == VpnPhase.connecting;
    if (_active) {
      unawaited(_send({'action': 'rules', 'rules': _routingRules()}));
    }
  }

  @override
  void selectNode(ProxyNode node) {
    if (_active &&
        node.id != null &&
        snapshot.nodes.any((n) => n.id == node.id && n.selectable)) {
      unawaited(_send({'action': 'select', 'node_id': node.id}));
    }
  }

  void selectAutomatically() {
    if (_active) unawaited(_send({'action': 'auto'}));
  }

  @override
  void proxyDomain(DomainSuggestion suggestion) =>
      rules.addUserRule(suggestion.host);

  Future<void> refresh() async {
    if (!_disposed && host.pollsStatus) await _send(null);
  }

  Future<void> _send(
    Map<String, Object?>? command, {
    bool startIfStopped = false,
  }) async {
    final revision = ++_revision;
    _poll?.cancel();
    try {
      final request = command == null ? null : jsonEncode(command);
      if (request != null && utf8.encode(request).length >= 1 << 20) {
        _failure('订阅和规则过多，请减少后重试');
        return;
      }
      final response =
          await (request == null ? host.status() : host.command(request))
              .timeout(
                Duration(seconds: command?['action'] == 'start' ? 90 : 12),
              );
      if (_disposed || revision != _revision) return;
      if (response != null) _receive(response);
      if (startIfStopped &&
          response != null &&
          revision == _revision &&
          !_disposed &&
          snapshot.phase == VpnPhase.stopped) {
        _start();
      }
    } on Object {
      if (!_disposed && revision == _revision) _failure();
    }
  }

  ProxyNode _node(Map<String, dynamic> value, {bool manual = false}) =>
      ProxyNode(
        id: value['id'] as String,
        name: value['name'] as String,
        country: value['country'] as String? ?? '地区未知',
        area: value['city'] as String?,
        latencyMs: value['latency_ms'] as int?,
        probeStatus: value['probe_status'] as String?,
        selectionKind: manual
            ? NodeSelectionKind.manual
            : NodeSelectionKind.automatic,
      );

  void _receive(String raw) {
    if (_disposed) return;
    try {
      if (raw == _lastSummary && _active && !_stopping && !_rulesPending) {
        _schedulePoll();
        return;
      }
      final state = jsonDecode(raw) as Map<String, dynamic>;
      final phase = switch (state['state']) {
        'connecting' => VpnPhase.connecting,
        'running' => VpnPhase.running,
        'direct' => VpnPhase.noNodes,
        'stopped' => VpnPhase.stopped,
        'failed' => VpnPhase.failed,
        _ => throw const FormatException(),
      };
      if (_stopping && phase != VpnPhase.stopped && phase != VpnPhase.failed) {
        _schedulePoll();
        return;
      }
      if ((phase == VpnPhase.running || phase == VpnPhase.noNodes) &&
          !_confirmed(state)) {
        _failure('转发引擎未确认 VPN 已开启');
        return;
      }
      _stopping = false;
      if (phase == VpnPhase.stopped && _restart) {
        _restart = false;
        _start();
        return;
      }
      _restart = false;
      final running = phase == VpnPhase.running;
      final reports = state['source_status'] as Map<String, dynamic>?;
      if (reports != null ||
          phase == VpnPhase.stopped ||
          phase == VpnPhase.failed) {
        _sourceStatuses = Map.unmodifiable({
          if (reports != null)
            for (final entry in reports.entries)
              if (_sources.containsKey(entry.key))
                entry.key: SourceSyncStatus.fromJson(
                  entry.value as Map<String, dynamic>,
                ),
        });
      }
      _measuring = state['measuring'] == true;
      final progress = state['progress'] as Map?;
      _progress = null;
      if (progress != null && _measuring) {
        final stage = switch (progress['stage']) {
          'subscriptions' => '订阅',
          'preparing' => '检查地址',
          _ => 'HTTPS',
        };
        _progress = '$stage ${progress['completed']} / ${progress['total']}';
      }
      final display =
          running ||
          phase == VpnPhase.noNodes ||
          phase == VpnPhase.connecting && progress != null;
      final version = display ? state['nodes_version'] as String? : null;
      final reuse = version != null && _nodeVersion == version;
      _nodeVersion = version;
      _nodeCount = state['node_count'] as int? ?? 0;
      if (!reuse) {
        _pageError = false;
        _replacePage =
            version != null &&
            _nodeCount > 0 &&
            snapshot.nodes.isNotEmpty &&
            (progress != null || snapshot.nodes.first.probeStatus != null);
      }
      _publish(
        VpnSnapshot(
          phase: phase,
          message: state['message'] as String?,
          node: running
              ? _node(
                  state['node'] as Map<String, dynamic>,
                  manual: state['manual'] == true,
                )
              : null,
          nodes: reuse || _replacePage
              ? snapshot.nodes
              : display
              ? [
                  for (final item in state['nodes'] as List? ?? const [])
                    _node(item as Map<String, dynamic>),
                ]
              : const [],
          suggestions: phase == VpnPhase.noNodes || running
              ? [
                  for (final item in state['failures'] as List? ?? const [])
                    DomainSuggestion(
                      host: item['host'] as String,
                      failureStage: '直连失败 · ${item['count']} 次',
                    ),
                ]
              : const [],
        ),
      );
      _lastSummary = version != null || phase == VpnPhase.noNodes ? raw : null;
      if (_active && _rulesPending) {
        _rulesChanged();
      } else if (_active || phase == VpnPhase.connecting) {
        _schedulePoll();
      }
    } on Object {
      _failure();
    }
  }

  void _schedulePoll() {
    if (!host.pollsStatus || _disposed) return;
    _poll?.cancel();
    _poll = Timer(const Duration(milliseconds: 1500), refresh);
  }

  void _failure([String message = '无法确认 VPN 状态，请检查系统 VPN 服务']) {
    _poll?.cancel();
    _restart = false;
    _stopping = false;
    _publish(VpnSnapshot(phase: VpnPhase.failed, message: message));
  }

  void _publish(VpnSnapshot next) {
    _lastSummary = null;
    if (next.phase != VpnPhase.running && next.phase != VpnPhase.noNodes) {
      _replacePage = false;
      _nodeVersion = null;
      _nodeCount = 0;
    }
    _snapshot = next;
    notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    _poll?.cancel();
    rules.removeListener(_rulesChanged);
    subscriptions.removeListener(_sourcesChanged);
    unawaited(_events.cancel());
    host.dispose();
    super.dispose();
  }
}
