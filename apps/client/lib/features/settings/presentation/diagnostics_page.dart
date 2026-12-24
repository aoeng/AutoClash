import 'package:material_ui/material_ui.dart';

import '../../../app/client_page.dart';

import '../../../app/app_theme.dart';
import '../../home/application/windows_proxy_controller.dart';
import '../../home/domain/node_measurement.dart';
import '../../home/domain/session_rates.dart';
import '../../home/domain/vpn_snapshot.dart';
import '../../home/presentation/widgets/status_copy.dart';

class DiagnosticsPage extends StatelessWidget {
  const DiagnosticsPage({required this.windows, super.key});

  final WindowsProxyController windows;

  @override
  Widget build(BuildContext context) {
    final palette = context.palette;
    return ClientPage(
      title: '本机诊断',
      width: 760,
      child: SafeArea(
        child: AnimatedBuilder(
          animation: Listenable.merge([windows, windows.subscriptions]),
          builder: (context, _) {
            final snapshot = windows.snapshot;
            final events = windows.events;
            final anomalies = snapshot.suggestions.length;
            final report = windows.grouped
                ? windows.background
                : windows.measurement;
            final connection = connectionTitle(
              snapshot.phase,
              windowsTun: windows.useTun,
              systemProxy: !windows.useTun,
            );
            return ListView.builder(
              padding: const EdgeInsets.fromLTRB(20, 8, 20, 24),
              itemCount: 1 + (events.isEmpty ? 1 : events.length),
              itemBuilder: (context, index) {
                if (index == 0) {
                  return Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Container(
                        padding: const EdgeInsets.symmetric(
                          horizontal: 16,
                          vertical: 10,
                        ),
                        decoration: BoxDecoration(
                          color: palette.surface,
                          borderRadius: controlRadius,
                        ),
                        child: Column(
                          children: [
                            _Summary('当前连接', connection),
                            if (snapshot.phase == VpnPhase.running ||
                                snapshot.phase == VpnPhase.noNodes)
                              ValueListenableBuilder<SessionRates>(
                                valueListenable: windows.rates,
                                builder: (context, rates, _) => Column(
                                  children: [
                                    _Summary(
                                      '连接时长',
                                      SessionRates.duration(
                                        windows.connectedSeconds,
                                      ),
                                    ),
                                    _Summary(
                                      '当前速率',
                                      '↑ ${SessionRates.format(rates.up)}  ↓ ${SessionRates.format(rates.down)}',
                                    ),
                                  ],
                                ),
                              ),
                            if (windows.useTun)
                              _Summary('TUN 服务', windows.service.label),
                            if (windows.grouped)
                              for (final group in windows.groups)
                                _Summary(
                                  group.group.label,
                                  _outlet(group.node, group.manual),
                                ),
                            if (!windows.grouped && snapshot.node != null)
                              _Summary(
                                '普通代理',
                                _outlet(
                                  snapshot.node,
                                  snapshot.node?.selectionKind ==
                                      NodeSelectionKind.manual,
                                ),
                              ),
                            const Divider(),
                            _Summary('节点测速', _measurement(report)),
                            _Summary('订阅来源', _sources()),
                            _Summary('分流建议', '$anomalies 条'),
                            _Summary(
                              '收藏 / 黑名单',
                              '${windows.nodePolicy.favorites.length} / ${windows.nodePolicy.blocked.length}',
                            ),
                            if (windows.grouped)
                              _Summary(
                                '各组可选节点',
                                windows.groups
                                    .map(
                                      (g) =>
                                          '${g.group.label} ${g.nodes.length}',
                                    )
                                    .join(' · '),
                              ),
                          ],
                        ),
                      ),
                      const SizedBox(height: 12),
                      if (snapshot.phase == VpnPhase.failed ||
                          snapshot.phase == VpnPhase.noNodes ||
                          windows.sourceStatuses.values.any(
                            (s) => s.failures > 0,
                          ))
                        ExpansionTile(
                          tilePadding: EdgeInsets.zero,
                          title: const Text('排查建议'),
                          expandedAlignment: Alignment.centerLeft,
                          children: [
                            if (snapshot.phase == VpnPhase.failed)
                              Text(
                                snapshot.message ??
                                    (windows.useTun
                                        ? '请先检查 TUN 服务与路由恢复状态。'
                                        : '请检查系统代理与网络状态。'),
                              ),
                            if (snapshot.phase == VpnPhase.noNodes)
                              Text(
                                windows.nodePolicy.blocked.isEmpty
                                    ? '请检查订阅并重新测速。'
                                    : '检查黑名单和订阅，再重新测速。',
                              ),
                            for (final advice
                                in windows.sourceStatuses.values
                                    .map((s) => s.advice)
                                    .whereType<String>()
                                    .toSet())
                              Text(advice),
                          ],
                        ),
                      const SizedBox(height: 12),
                      Wrap(
                        alignment: WrapAlignment.spaceBetween,
                        crossAxisAlignment: WrapCrossAlignment.center,
                        spacing: 12,
                        children: [
                          Text(
                            '本机事件 · ${events.length}',
                            style: Theme.of(context).textTheme.titleSmall,
                          ),
                          TextButton(
                            onPressed: events.isEmpty && anomalies == 0
                                ? null
                                : windows.clearDiagnostics,
                            child: const Text('清空记录'),
                          ),
                        ],
                      ),
                    ],
                  );
                }
                if (events.isEmpty) {
                  return Text(
                    '暂无运行事件',
                    style: TextStyle(color: palette.mutedInk),
                  );
                }
                final event = events[index - 1];
                final local = event.at.toLocal();
                final time = MaterialLocalizations.of(context).formatTimeOfDay(
                  TimeOfDay.fromDateTime(local),
                  alwaysUse24HourFormat: true,
                );
                return Padding(
                  padding: const EdgeInsets.symmetric(vertical: 8),
                  child: Row(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(
                        '${local.month}/${local.day} $time:${local.second.toString().padLeft(2, '0')}',
                        style: TextStyle(fontSize: 12, color: palette.mutedInk),
                      ),
                      const SizedBox(width: 12),
                      Expanded(child: Text(event.message)),
                    ],
                  ),
                );
              },
            );
          },
        ),
      ),
    );
  }

  String _outlet(ProxyNode? node, bool manual) {
    if (node == null) return '直连';
    return '${manual ? '手动' : '自动'} · ${node.region} · ${node.latencyLabel}';
  }

  String _measurement(MeasurementSnapshot report) {
    if (windows.cancelingMeasurement) return '正在取消';
    final stage = switch (report.stage) {
      MeasurementStage.idle => '空闲',
      MeasurementStage.subscriptions => '刷新订阅',
      MeasurementStage.preparing => '检查地址',
      MeasurementStage.https => 'HTTPS 测速',
      MeasurementStage.udp => 'UDP 测速',
      MeasurementStage.download => '下载测速',
      MeasurementStage.done => '已测',
      MeasurementStage.failed => '测速失败',
      MeasurementStage.canceled => '已取消',
    };
    if (report.stage == MeasurementStage.done && report.total == 0) {
      return '暂无节点';
    }
    if (report.total == 0) return stage;
    return '$stage ${report.completed} / ${report.total}';
  }

  String _sources() {
    final sources = windows.subscriptions.sources;
    var enabled = 0;
    var failed = 0;
    var synced = 0;
    for (final source in sources) {
      if (!source.enabled) continue;
      enabled++;
      final status = windows.sourceStatuses[source.id];
      final updated = status?.updated;
      final failure = status?.failed;
      if (failure != null && (updated == null || failure.isAfter(updated))) {
        failed++;
      } else if (updated != null) {
        synced++;
      }
    }
    return [
      '已启用 $enabled / ${sources.length}',
      if (enabled > 0) '同步成功 $synced',
      if (failed > 0) '失败 $failed',
      if (enabled > synced + failed) '待同步 ${enabled - synced - failed}',
    ].join(' · ');
  }
}

class _Summary extends StatelessWidget {
  const _Summary(this.label, this.value);

  final String label;
  final String value;

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 6),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(label, style: TextStyle(color: context.palette.mutedInk)),
          const SizedBox(width: 12),
          Expanded(child: Text(value, textAlign: TextAlign.end)),
        ],
      ),
    );
  }
}
