import 'package:material_ui/material_ui.dart';

import '../../../app/app_theme.dart';
import '../../../app/client_page.dart';
import '../../rules/domain/proxy_domain_rule.dart';
import '../../subscriptions/application/subscriptions_controller.dart';
import '../../subscriptions/presentation/subscriptions_page.dart';
import '../application/native_vpn_controller.dart';
import '../application/vpn_controller.dart';
import '../application/windows_proxy_controller.dart';
import '../domain/node_measurement.dart';
import '../domain/vpn_snapshot.dart';
import 'widgets/measurement_results.dart';
import 'widgets/node_picker_sheet.dart';

class NodesPage extends StatefulWidget {
  const NodesPage({
    required this.controller,
    this.windows,
    this.openSubscriptions,
    super.key,
  });

  final VoidCallback? openSubscriptions;

  final VpnController controller;
  final WindowsProxyController? windows;
  @override
  State<NodesPage> createState() => _NodesPageState();
}

class _NodesPageState extends State<NodesPage> {
  final _search = TextEditingController();
  bool _lowLatency = false;
  VpnController get controller => widget.controller;
  WindowsProxyController? get windows => widget.windows;
  @override
  void initState() {
    super.initState();
    windows?.watchMeasurements(true);
  }

  @override
  void didUpdateWidget(NodesPage oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.windows != windows) {
      oldWidget.windows?.watchMeasurements(false);
      windows?.watchMeasurements(true);
    }
  }

  @override
  void dispose() {
    windows?.watchMeasurements(false);
    _search.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final palette = context.palette;
    final vpn = controller;
    final native = vpn is NativeVpnController ? vpn : null;
    return ClientPage(
      title: '节点',
      child: AnimatedBuilder(
        animation: Listenable.merge([vpn, native?.subscriptions]),
        builder: (context, _) {
          final snapshot = controller.snapshot;
          if (native != null &&
              native.hasMoreNodes &&
              native.needsFirstPage &&
              !native.loadingNodes &&
              !native.pageError) {
            WidgetsBinding.instance.addPostFrameCallback((_) {
              if (mounted && native.needsFirstPage) native.loadNextPage();
            });
          }
          final query = _search.text.trim().toLowerCase();
          final nodes = native == null || (query.isEmpty && !_lowLatency)
              ? snapshot.nodes
              : snapshot.nodes
                    .where(
                      (n) =>
                          (!_lowLatency ||
                              (n.selectable &&
                                  n.latencyMs != null &&
                                  n.latencyMs! <= 100)) &&
                          (query.isEmpty ||
                              n.name.toLowerCase().contains(query) ||
                              n.region.toLowerCase().contains(query)),
                    )
                    .toList(growable: false);
          final windows = this.windows;
          final background = windows?.background;
          final measurement =
              background != null &&
                  (background.nodes.isNotEmpty ||
                      background.stage == MeasurementStage.done)
              ? background
              : windows?.measurement;
          if (native != null &&
              native.nodeCount == 0 &&
              !native.measuring &&
              !native.subscriptions.sources.any((s) => s.enabled)) {
            return _NoSubscriptions(
              native.subscriptions,
              widget.openSubscriptions,
            );
          }
          if (windows != null &&
              !windows.hasInitializedNodes &&
              !windows.measurement.busy &&
              !windows.background.busy &&
              !windows.initializingInSession &&
              !windows.cancelingMeasurement) {
            if (!windows.subscriptions.sources.any((s) => s.enabled)) {
              return _NoSubscriptions(
                windows.subscriptions,
                widget.openSubscriptions,
                windows: windows,
              );
            }
            final result = windows.grouped
                ? windows.background
                : windows.measurement;
            return _EmptyNodes(
              title: result.stage == MeasurementStage.failed ? '测速失败' : '暂无节点',
              details: result.message,
            );
          }
          final sourceTitles = {
            if (windows != null)
              for (final source in windows.subscriptions.sources)
                source.id: source.name,
          };
          return CustomScrollView(
            slivers: [
              if (native != null) ...[
                SliverToBoxAdapter(
                  child: ListTile(
                    title: Text(
                      native.progress != null
                          ? '${native.progress} · ${native.nodeCount} 个节点'
                          : native.nodeCount == 0
                          ? (native.measuring ? '正在测速' : '暂无可用节点')
                          : query.isNotEmpty || _lowLatency
                          ? '匹配 ${nodes.length} / ${snapshot.nodes.length}'
                          : snapshot.nodes.isNotEmpty &&
                                snapshot.nodes.first.probeStatus != null
                          ? '${native.nodeCount} 个节点'
                          : '${native.nodeCount} 个可用节点',
                    ),
                    trailing:
                        snapshot.node?.selectionKind == NodeSelectionKind.manual
                        ? TextButton(
                            onPressed: native.selectAutomatically,
                            child: const Text('恢复自动'),
                          )
                        : null,
                  ),
                ),
                if (native.canMeasure || native.nodeCount > 0)
                  SliverToBoxAdapter(
                    child: Padding(
                      padding: const EdgeInsets.symmetric(horizontal: 16),
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          if (native.nodeCount > 0)
                            TextField(
                              controller: _search,
                              onChanged: (_) => setState(() {}),
                              decoration: InputDecoration(
                                prefixIcon: const Icon(Icons.search, size: 19),
                                hintText: native.hasMoreNodes
                                    ? '搜索已加载节点'
                                    : '搜索名称或地区',
                                suffixIcon: _search.text.isEmpty
                                    ? null
                                    : IconButton(
                                        tooltip: '清空搜索',
                                        icon: const Icon(Icons.close, size: 18),
                                        onPressed: () =>
                                            setState(_search.clear),
                                      ),
                              ),
                            ),
                          const SizedBox(height: 8),
                          Wrap(
                            spacing: 10,
                            crossAxisAlignment: WrapCrossAlignment.center,
                            children: [
                              if (native.nodeCount > 0)
                                FilterChip(
                                  label: const Text('≤ 100 ms'),
                                  selected: _lowLatency,
                                  onSelected: (value) =>
                                      setState(() => _lowLatency = value),
                                ),
                              if (native.canMeasure)
                                OutlinedButton(
                                  onPressed: native.toggleMeasurement,
                                  child: Text(
                                    native.measuring ? '取消测速' : '重新测速',
                                  ),
                                ),
                            ],
                          ),
                          if (native.measuring)
                            const LinearProgressIndicator(minHeight: 2),
                        ],
                      ),
                    ),
                  ),
              ],
              if (windows != null)
                SliverToBoxAdapter(child: _MeasurementActions(windows)),
              if (windows != null && windows.grouped)
                SliverToBoxAdapter(
                  child: Padding(
                    padding: const EdgeInsets.symmetric(horizontal: 20),
                    child: Column(
                      children: [
                        for (final group in windows.groups)
                          _GroupRow(controller: windows, group: group),
                      ],
                    ),
                  ),
                ),
              if (windows?.grouped != true && nodes.isNotEmpty)
                SliverPadding(
                  padding: const EdgeInsets.fromLTRB(20, 8, 20, 8),
                  sliver: SliverList.builder(
                    itemCount: nodes.length,
                    itemBuilder: (context, index) {
                      final node = nodes[index];
                      final selected =
                          node.selectionId == snapshot.node?.selectionId;
                      return Padding(
                        key: ValueKey(node.selectionId),
                        padding: EdgeInsets.zero,
                        child: _NodeCard(
                          node: selected ? snapshot.node! : node,
                          selected: selected,
                          palette: palette,
                          onTap:
                              node.selectable &&
                                  (native == null ||
                                      !native.measuring ||
                                      selected)
                              ? () => controller.selectNode(node)
                              : null,
                        ),
                      );
                    },
                  ),
                ),
              if (native != null && native.hasMoreNodes)
                SliverToBoxAdapter(child: _LoadPage(native)),
              if (measurement != null && measurement.nodes.isNotEmpty)
                MeasurementResults(
                  windows: windows,
                  nodes: measurement.nodes,
                  tests: measurement.tests,
                  sourceTitles: sourceTitles,
                  active: {
                    ProxyGroup.proxy: ?snapshot.node?.id,
                    if (windows != null && windows.grouped)
                      for (final group in windows.groups)
                        group.group: ?group.node?.id,
                  },
                ),
            ],
          );
        },
      ),
    );
  }
}

class _NoSubscriptions extends StatelessWidget {
  const _NoSubscriptions(
    this.subscriptions,
    this.openSubscriptions, {
    this.windows,
  });
  final SubscriptionsController subscriptions;
  final WindowsProxyController? windows;
  final VoidCallback? openSubscriptions;
  @override
  Widget build(BuildContext context) => _EmptyNodes(
    title: '未启用订阅',
    label: '管理订阅',
    onPressed:
        openSubscriptions ??
        () => Navigator.of(context).push(
          MaterialPageRoute<void>(
            builder: (_) =>
                SubscriptionsPage(controller: subscriptions, windows: windows),
          ),
        ),
  );
}

class _EmptyNodes extends StatelessWidget {
  const _EmptyNodes({
    required this.title,
    this.label,
    this.onPressed,
    this.details,
  });
  final String title;
  final String? label, details;
  final VoidCallback? onPressed;
  @override
  Widget build(BuildContext context) {
    return Center(
      child: SingleChildScrollView(
        padding: const EdgeInsets.all(24),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            Icon(Icons.hub_outlined, size: 48, color: context.palette.mutedInk),
            const SizedBox(height: 16),
            Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                Text(title, style: Theme.of(context).textTheme.titleMedium),
                if (details case final message?) DetailButton('测速详情', message),
              ],
            ),
            if (label case final text?) ...[
              const SizedBox(height: 20),
              FilledButton(onPressed: onPressed, child: Text(text)),
            ],
          ],
        ),
      ),
    );
  }
}

class _GroupRow extends StatelessWidget {
  const _GroupRow({required this.controller, required this.group});

  final WindowsProxyController controller;
  final WindowsNodeGroup group;

  @override
  Widget build(BuildContext context) {
    final node = group.node;
    return ListTile(
      title: Row(
        children: [
          Text(
            group.group.label,
            style: const TextStyle(fontWeight: FontWeight.w600),
          ),
          const SizedBox(width: 14),
          Expanded(
            child: Text(
              node?.name ?? '直连',
              style: TextStyle(color: context.palette.mutedInk, fontSize: 13),
              overflow: TextOverflow.ellipsis,
            ),
          ),
        ],
      ),
      trailing: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          if (group.manual)
            TextButton(
              onPressed: () => controller.selectGroupAutomatically(group.group),
              child: const Text('恢复自动'),
            ),
          IconButton(
            tooltip: '切换${group.group.label}节点',
            onPressed: group.nodes.isEmpty
                ? null
                : () => showModalBottomSheet<void>(
                    context: context,
                    builder: (sheetContext) => NodePickerSheet(
                      nodes: group.nodes,
                      current: node,
                      onSelect: (node) {
                        controller.selectGroupNode(group.group, node);
                        Navigator.of(sheetContext).pop();
                      },
                    ),
                  ),
            icon: const Icon(Icons.swap_horiz_rounded),
          ),
        ],
      ),
    );
  }
}

class _MeasurementActions extends StatelessWidget {
  const _MeasurementActions(this.windows);

  final WindowsProxyController windows;

  @override
  Widget build(BuildContext context) => ListenableBuilder(
    listenable: windows.measurementProgress,
    builder: (context, _) => _content(context),
  );

  Widget _content(BuildContext context) {
    final result = windows.grouped ? windows.background : windows.measurement;
    final label = windows.cancelingMeasurement
        ? '正在取消'
        : switch (result.stage) {
            MeasurementStage.idle => null,
            MeasurementStage.subscriptions =>
              result.total > 0
                  ? '刷新订阅 ${result.completed} / ${result.total}'
                  : '正在刷新订阅并去重',
            MeasurementStage.preparing =>
              result.total == 0
                  ? '正在继续测速'
                  : '检查节点地址 ${result.completed} / ${result.total}',
            MeasurementStage.https =>
              'HTTPS 测速 ${result.completed} / ${result.total}',
            MeasurementStage.udp =>
              'UDP 测速 ${result.completed} / ${result.total}',
            MeasurementStage.download =>
              '下载测速 ${result.completed} / ${result.total}',
            MeasurementStage.done =>
              result.total == 0
                  ? '暂无节点'
                  : result.deferred > 0
                  ? '已测 ${result.completed} / ${result.total} · 待测 ${result.pending} · 暂缓 ${result.deferred}'
                  : result.pending > 0
                  ? '已测 ${result.completed} / ${result.total} · 待测 ${result.pending}'
                  : '已测 ${result.completed} / ${result.total} 个节点',
            MeasurementStage.failed => '测速失败',
            MeasurementStage.canceled => '已取消测速',
          };
    return Padding(
      padding: const EdgeInsets.fromLTRB(20, 8, 20, 12),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Wrap(
            crossAxisAlignment: WrapCrossAlignment.center,
            spacing: 8,
            runSpacing: 4,
            children: [
              if (windows.initializingInSession ||
                  !windows.grouped && result.busy)
                TextButton(
                  onPressed: windows.cancelingMeasurement
                      ? null
                      : windows.cancelMeasurement,
                  child: const Text('取消'),
                ),
              if (result.scanTotal > 0)
                Text('本轮 ${result.scanChecked} / ${result.scanTotal}'),
              if (label != null)
                Text(
                  label,
                  style: TextStyle(
                    color: context.palette.mutedInk,
                    fontSize: 13,
                  ),
                ),
              if (result.message case final message?)
                DetailButton(
                  result.stage == MeasurementStage.failed ? '测速失败' : '测速详情',
                  message,
                ),
            ],
          ),
          if (result.busy) ...[
            const SizedBox(height: 8),
            LinearProgressIndicator(
              value: result.total > 0 ? result.completed / result.total : null,
            ),
          ],
        ],
      ),
    );
  }
}

class _NodeCard extends StatelessWidget {
  const _NodeCard({
    required this.node,
    required this.selected,
    required this.palette,
    required this.onTap,
  });

  final ProxyNode node;
  final bool selected;
  final AppPalette palette;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    return InkWell(
      onTap: onTap,
      child: Container(
        constraints: const BoxConstraints(minHeight: 54),
        decoration: BoxDecoration(
          border: Border(bottom: BorderSide(color: palette.line)),
        ),
        child: Row(
          children: [
            Icon(
              selected ? Icons.check_circle : Icons.circle_outlined,
              size: 17,
              color: selected ? palette.ink : palette.mutedInk,
            ),
            const SizedBox(width: 12),
            Expanded(
              child: Text(
                node.name,
                overflow: TextOverflow.ellipsis,
                style: const TextStyle(fontWeight: FontWeight.w600),
              ),
            ),
            if (node.selectionKind == NodeSelectionKind.manual)
              const Text('手动', style: TextStyle(fontSize: 12)),
            if (MediaQuery.sizeOf(context).width > 600)
              SizedBox(
                width: 150,
                child: Text(
                  node.region,
                  overflow: TextOverflow.ellipsis,
                  style: TextStyle(color: palette.mutedInk, fontSize: 12),
                ),
              ),
            const SizedBox(width: 12),
            Text(node.latencyLabel, style: mono),
          ],
        ),
      ),
    );
  }
}

class _LoadPage extends StatefulWidget {
  const _LoadPage(this.native);
  final NativeVpnController native;
  @override
  State<_LoadPage> createState() => _LoadPageState();
}

class _LoadPageState extends State<_LoadPage> {
  @override
  Widget build(BuildContext context) {
    final native = widget.native;
    return TextButton(
      onPressed: native.loadingNodes ? null : native.loadNextPage,
      child: Text(
        native.loadingNodes
            ? '加载中…'
            : native.pageError
            ? '读取失败，点此重试'
            : '加载更多 · ${native.snapshot.nodes.length}/${native.nodeCount}',
      ),
    );
  }
}
