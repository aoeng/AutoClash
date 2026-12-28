import 'dart:async';

import 'package:flutter/foundation.dart' show mapEquals;
import 'package:material_ui/material_ui.dart';

import '../../../../app/app_theme.dart';
import '../../../rules/domain/proxy_domain_rule.dart';
import '../../domain/node_measurement.dart';
import '../../domain/node_policy.dart';
import '../../application/windows_proxy_controller.dart';

enum _ProbeStatus {
  passed('通过'),
  failed('失败'),
  queued('排队中'),
  deferred('暂缓测速'),
  testing('测速中'),
  unavailable('不可用'),
  blocked('黑名单'),
  backoff('退避中');

  const _ProbeStatus(this.label);
  final String label;

  static _ProbeStatus of(NodeMeasurement node, LiveProbe? live) =>
      switch (live?.status ?? node.status) {
        'testing' => testing,
        'passed' => passed,
        'failed' => failed,
        'unavailable' => unavailable,
        'queued' => queued,
        'deferred' => deferred,
        'blocked' => blocked,
        'backoff' => backoff,
        _ => node.passed ? passed : failed,
      };
}

class MeasurementResults extends StatefulWidget {
  const MeasurementResults({
    required this.nodes,
    this.tests = const {},
    this.windows,
    required this.sourceTitles,
    required this.active,
    super.key,
  });

  final WindowsProxyController? windows;
  final List<NodeMeasurement> nodes;
  final Map<String, LiveProbe> tests;
  final Map<String, String> sourceTitles;
  final Map<ProxyGroup, String> active;

  @override
  State<MeasurementResults> createState() => _MeasurementResultsState();
}

class _MeasurementResultsState extends State<MeasurementResults> {
  ProxyGroup? _group;
  String? _country;
  _ProbeStatus? _status;
  NodeMark? _mark;
  bool _fast = false;
  final _query = TextEditingController();
  Timer? _debounce;
  String _search = '';
  List<NodeMeasurement>? _indexed;
  final _byId = <String, _ProbeStatus>{};
  final _countries = <String>{};
  int _ready = 0, _pending = 0, _unavailable = 0;
  final _matches = <NodeMeasurement, String>{};
  List<NodeMeasurement>? _filtered;
  Object? _filterKey;
  Map<String, String>? _titles;

  void _index() {
    if (!mapEquals(_titles, widget.sourceTitles)) {
      _titles = widget.sourceTitles;
      _matches.clear();
      _filtered = null;
    }
    if (identical(_indexed, widget.nodes)) return;
    _indexed = widget.nodes;
    _filtered = null;
    _byId.clear();
    _countries.clear();
    _matches.clear();
    _ready = _pending = _unavailable = 0;
    for (final n in widget.nodes) {
      _countries.add(n.country ?? '');
      final status = _ProbeStatus.of(n, null);
      if (n.id != null) _byId[n.id!] = status;
      if (status == _ProbeStatus.passed) _ready++;
      if (status == _ProbeStatus.queued || status == _ProbeStatus.testing) {
        _pending++;
      }
      if (status == _ProbeStatus.unavailable) _unavailable++;
    }
  }

  void _searchChanged(String value) {
    _debounce?.cancel();
    void apply() => setState(() => _search = value.trim().toLowerCase());
    if (widget.nodes.length < 1000 || value.isEmpty) {
      apply();
    } else {
      _debounce = Timer(const Duration(milliseconds: 180), apply);
    }
  }

  @override
  void dispose() {
    _debounce?.cancel();
    _query.dispose();
    super.dispose();
  }

  void _markNode(String id, NodeMark mark) {
    final windows = widget.windows!;
    final next = windows.nodePolicy.change(id: id, mark: mark);
    if (next.favorites.length + next.blocked.length > 1024) {
      ScaffoldMessenger.of(context)
          .showSnackBar(const SnackBar(content: Text('收藏和黑名单最多 1024 个节点')));
      return;
    }
    windows.updateNodePolicy(next);
  }

  void _reset() => setState(() {
    _group = null;
    _country = null;
    _status = null;
    _debounce?.cancel();
    _query.clear();
    _search = '';
    _mark = null;
    _fast = false;
  });

  @override
  Widget build(BuildContext context) {
    _index();
    final countries = {?_country, ..._countries}.toList()..sort();
    final query = _search;
    final windows = widget.windows;
    final policy = windows?.nodePolicy ?? const NodePolicy();
    var ready = _ready, pending = _pending, unavailable = _unavailable;
    var retryingHidden = false;
    for (final entry in widget.tests.entries) {
      final old = _byId[entry.key];
      if (old == null) continue;
      if (old == _ProbeStatus.passed) ready--;
      if (old == _ProbeStatus.queued || old == _ProbeStatus.testing) pending--;
      if (old == _ProbeStatus.unavailable) {
        unavailable--;
        retryingHidden = true;
      }
      if (entry.value.status == 'passed') ready++;
      if (entry.value.status == 'testing') pending++;
    }
    // Live probe counters should not rescan the entire inventory on each tick.
    final key = (
      _group,
      _country,
      _status,
      _mark,
      _fast,
      query,
      policy,
      _fast || _status != null || retryingHidden ? widget.tests : null,
    );
    if (_filterKey != key) {
      _filterKey = key;
      _filtered = null;
    }
    final terms = query.isEmpty
        ? const <String>[]
        : query.split(RegExp(r'\s+'));
    final filtered = _filtered ??=
        (_group == null &&
            _country == null &&
            _status == null &&
            _mark == null &&
            !_fast &&
            query.isEmpty &&
            unavailable == 0)
        ? widget.nodes
        : widget.nodes
              .where((node) {
                final live = widget.tests[node.id];
                final status = _ProbeStatus.of(node, live);
                if (status == _ProbeStatus.unavailable &&
                    _status == null &&
                    query.isEmpty &&
                    _mark == null) {
                  return false;
                }
                if (terms.isNotEmpty) {
                  final haystack = _matches[node] ??= [
                    node.name,
                    node.region,
                    node.protocol,
                    ...node.sourceIds.map(
                      (id) => widget.sourceTitles[id] ?? id,
                    ),
                  ].join(' ').toLowerCase();
                  if (!terms.every(haystack.contains)) return false;
                }
                final mark = policy.markOf(node.id);
                if (_mark != null && _mark != mark) return false;
                if (_fast &&
                    (status != _ProbeStatus.passed ||
                        (live?.latencyMs ?? node.latencyMs) > 100 ||
                        mark == NodeMark.blocked)) {
                  return false;
                }
                if (_status == _ProbeStatus.passed &&
                    mark == NodeMark.blocked) {
                  return false;
                }
                if (_group != null && !node.groups.contains(_group!.name)) {
                  return false;
                }
                if (_country != null && (node.country ?? '') != _country) {
                  return false;
                }
                return _status == null || _status == status;
              })
              .toList(growable: false);
    return SliverPadding(
      padding: const EdgeInsets.fromLTRB(20, 12, 20, 24),
      sliver: SliverMainAxisGroup(
        slivers: [
          SliverToBoxAdapter(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  children: [
                    Expanded(child: Text('测速结果 · ${filtered.length}')),
                    if (_group != null ||
                        _country != null ||
                        _status != null ||
                        _mark != null ||
                        _fast ||
                        query.isNotEmpty)
                      TextButton(onPressed: _reset, child: const Text('重置')),
                  ],
                ),
                Wrap(
                  spacing: 14,
                  runSpacing: 6,
                  children: [
                    Text('共 ${widget.nodes.length}'),
                    Text('可用 $ready'),
                    Text('待测 $pending'),
                    if (unavailable > 0)
                      InkWell(
                        onTap: () =>
                            setState(() => _status = _ProbeStatus.unavailable),
                        child: Text('不可用 $unavailable'),
                      ),
                  ],
                ),
                const SizedBox(height: 10),
                TextField(
                  controller: _query,
                  onChanged: _searchChanged,
                  decoration: const InputDecoration(
                    isDense: true,
                    prefixIcon: Icon(Icons.search_rounded),
                    hintText: '名称、地区、协议或来源',
                  ),
                ),
                const SizedBox(height: 8),
                Wrap(
                  crossAxisAlignment: WrapCrossAlignment.center,
                  spacing: 12,
                  children: [
                    _filter(
                      '全部分组',
                      _group,
                      ProxyGroup.values,
                      (item) => item.label,
                      (value) => _group = value,
                    ),
                    _filter(
                      '全部地区',
                      _country,
                      countries,
                      (item) => item.isEmpty ? '地区未知' : item,
                      (value) => _country = value,
                    ),
                    _filter(
                      '全部状态',
                      _status,
                      _ProbeStatus.values,
                      (item) => item.label,
                      (value) => _status = value,
                    ),
                    if (windows != null)
                      _filter<NodeMark>(
                        '全部标记',
                        _mark,
                        [NodeMark.favorite, NodeMark.blocked],
                        (m) => m == NodeMark.favorite ? '收藏' : '黑名单',
                        (value) => _mark = value,
                      ),
                    FilterChip(
                      label: const Text('≤ 100 ms'),
                      selected: _fast,
                      onSelected: (value) => setState(() => _fast = value),
                    ),
                  ],
                ),
                if (filtered.isEmpty) const Text('没有符合条件的节点'),
              ],
            ),
          ),
          SliverList.builder(
            itemCount: filtered.length,
            itemBuilder: (context, index) {
              final node = filtered[index];
              final uses = [
                for (final group in widget.active.entries)
                  if (group.value == node.id) group.key.label,
              ];
              final row = _MeasurementRow(
                node,
                widget.sourceTitles,
                uses,
                widget.tests[node.id],
              );
              final id = node.id;
              if (windows == null || id == null) return row;
              final mark = policy.markOf(id);
              return Row(
                key: ValueKey(id),
                children: [
                  Expanded(child: row),
                  PopupMenuButton<NodeMark>(
                    tooltip: '节点偏好',
                    icon: Icon(switch (mark) {
                      NodeMark.favorite => Icons.star_rounded,
                      NodeMark.blocked => Icons.block_rounded,
                      _ => Icons.more_horiz_rounded,
                    }),
                    onSelected: (m) => _markNode(id, m),
                    itemBuilder: (_) => [
                      PopupMenuItem(
                        value: mark == NodeMark.favorite
                            ? NodeMark.normal
                            : NodeMark.favorite,
                        child: Text(mark == NodeMark.favorite ? '取消收藏' : '收藏'),
                      ),
                      PopupMenuItem(
                        value: mark == NodeMark.blocked
                            ? NodeMark.normal
                            : NodeMark.blocked,
                        child: Text(
                          mark == NodeMark.blocked ? '移出黑名单' : '加入黑名单',
                        ),
                      ),
                    ],
                  ),
                ],
              );
            },
          ),
        ],
      ),
    );
  }

  Widget _filter<T extends Object>(
    String title,
    T? value,
    List<T> options,
    String Function(T) label,
    ValueChanged<T?> update,
  ) {
    return DropdownButton<T>(
      borderRadius: controlRadius,
      underline: const SizedBox.shrink(),
      value: value,
      style: TextStyle(fontSize: 13, color: context.palette.ink),
      items: [
        DropdownMenuItem<T>(value: null, child: Text(title)),
        for (final option in options)
          DropdownMenuItem(value: option, child: Text(label(option))),
      ],
      onChanged: (next) => setState(() => update(next)),
    );
  }
}

String _failureLabel(String? failure) => switch (failure) {
  'unsupported' => '节点配置不受支持',
  'resolve' => '地址解析失败',
  'unreachable' || 'dial failed' => 'TCP 连接失败',
  'timeout' => 'HTTPS 超时',
  'https probe failed' => 'HTTPS 验证失败',
  'canceled' => '测试已取消',
  _ => '测速失败',
};

String _time(BuildContext context, DateTime at) {
  final locale = MaterialLocalizations.of(context);
  final clock = locale.formatTimeOfDay(
    TimeOfDay.fromDateTime(at),
    alwaysUse24HourFormat: true,
  );
  return '${locale.formatShortDate(at)} $clock:${at.second.toString().padLeft(2, '0')}';
}

String _udpLabel(NodeMeasurement node) {
  final received = node.udpReceived;
  if (received == null) return 'UDP 未验证';
  const samples = 3;
  final loss = ((samples - received) * 100 / samples).round();
  return [
    'UDP $received/$samples 回包',
    '丢包 $loss%',
    if (received > 0 && node.udpLatency != null) '${node.udpLatency} ms',
    if (received > 1 && node.udpJitter != null) '抖动 ${node.udpJitter} ms',
  ].join(' · ');
}

class _MeasurementRow extends StatelessWidget {
  const _MeasurementRow(this.node, this.sourceTitles, this.uses, this.live);

  final LiveProbe? live;

  final NodeMeasurement node;
  final Map<String, String> sourceTitles;
  final List<String> uses;

  @override
  Widget build(BuildContext context) {
    final status = _ProbeStatus.of(node, live);
    final latency = live?.latencyMs ?? node.latencyMs;
    final summary = switch (status) {
      _ProbeStatus.queued => '等待测速',
      _ProbeStatus.deferred => '来源可用率低 · 暂缓测速',
      _ProbeStatus.blocked => '黑名单 · 已跳过',
      _ProbeStatus.testing => '正在测试 HTTPS',
      _ProbeStatus.unavailable => '连续失败 · 等待复检',
      _ProbeStatus.backoff => '${_failureLabel(node.failure)} · 退避中',
      _ProbeStatus.failed => _failureLabel(node.failure),
      _ProbeStatus.passed => 'HTTPS $latency ms',
    };
    final speed = switch (node.downloadBps) {
      null => '下载未验证',
      0 => '下载测试失败',
      final bps => '${(bps * 8 / 1000000).toStringAsFixed(1)} Mb/s',
    };
    final location = node.region.isEmpty ? '地区未知' : node.region;
    final details = [
      if (uses.isNotEmpty) '当前出口 · ${uses.join('、')}',
      '$location · ${node.protocol} · $summary',
      if (status == _ProbeStatus.backoff && node.retryAt != null)
        '${_time(context, node.retryAt!)} 后重试',
      if (node.passed || node.udpReceived != null || node.downloadBps != null)
        '${_udpLabel(node)} · $speed',
    ];
    final p = context.palette;
    final wide = MediaQuery.sizeOf(context).width >= 640;
    final brief = switch (status) {
      _ProbeStatus.passed => '$latency ms',
      _ProbeStatus.backoff => '待重试',
      _ => status.label,
    };
    return InkWell(
      onTap: () => _showHistory(context, details),
      child: Container(
        constraints: const BoxConstraints(minHeight: 52),
        decoration: BoxDecoration(
          border: Border(bottom: BorderSide(color: p.line)),
        ),
        child: Row(
          children: [
            Icon(
              uses.isNotEmpty
                  ? Icons.radio_button_checked
                  : status == _ProbeStatus.passed
                  ? Icons.check_rounded
                  : status == _ProbeStatus.queued
                  ? Icons.more_horiz
                  : Icons.remove_rounded,
              size: 16,
              color: status == _ProbeStatus.passed ? p.ink : p.mutedInk,
            ),
            const SizedBox(width: 12),
            Expanded(
              child: Text(
                node.name,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: const TextStyle(fontWeight: FontWeight.w500),
              ),
            ),
            if (wide) ...[
              SizedBox(
                width: 128,
                child: Text(
                  location,
                  overflow: TextOverflow.ellipsis,
                  style: TextStyle(fontSize: 12, color: p.mutedInk),
                ),
              ),
              SizedBox(
                width: 96,
                child: Text(
                  node.protocol.toUpperCase(),
                  style: mono.copyWith(fontSize: 11, color: p.mutedInk),
                ),
              ),
            ],
            SizedBox(
              width: 78,
              child: Text(
                brief,
                textAlign: TextAlign.right,
                style: mono.copyWith(
                  color: status == _ProbeStatus.passed ? p.ink : p.mutedInk,
                ),
              ),
            ),
            const SizedBox(width: 10),
            Icon(Icons.chevron_right_rounded, size: 17, color: p.mutedInk),
          ],
        ),
      ),
    );
  }

  void _showHistory(BuildContext context, List<String> details) {
    final sources = node.sourceIds.map((id) => sourceTitles[id] ?? '未知来源');
    final groups = ProxyGroup.values
        .where((group) => node.groups.contains(group.name))
        .map((group) => group.label);
    final history = node.history.toList()..sort((a, b) => b.at.compareTo(a.at));
    showModalBottomSheet<void>(
      context: context,
      isScrollControlled: true,
      useSafeArea: true,
      builder: (context) => SafeArea(
        child: ConstrainedBox(
          constraints: BoxConstraints(
            maxHeight: MediaQuery.sizeOf(context).height * .8,
          ),
          child: ListView(
            shrinkWrap: true,
            padding: const EdgeInsets.all(20),
            children: [
              Text(node.name, style: Theme.of(context).textTheme.titleMedium),
              const SizedBox(height: 8),
              Text(details.join('\n')),
              if (node.status != 'queued')
                Text('最近测试 · ${_time(context, node.at)}'),
              if (groups.isNotEmpty) Text('候选分组 · ${groups.join('、')}'),
              if (sources.isNotEmpty) Text('订阅来源 · ${sources.join('、')}'),
              const Divider(height: 28),
              Text('测速历史', style: Theme.of(context).textTheme.titleSmall),
              if (history.isEmpty) const Text('暂无历史记录'),
              for (final entry in history)
                Padding(
                  padding: const EdgeInsets.only(top: 10),
                  child: Wrap(
                    alignment: WrapAlignment.spaceBetween,
                    spacing: 8,
                    children: [
                      Text(_time(context, entry.at)),
                      Text(
                        entry.passed
                            ? 'HTTPS ${entry.latencyMs} ms'
                            : _failureLabel(entry.failure),
                        style: TextStyle(
                          color: entry.passed
                              ? context.palette.link
                              : context.palette.error,
                        ),
                      ),
                    ],
                  ),
                ),
            ],
          ),
        ),
      ),
    );
  }
}
