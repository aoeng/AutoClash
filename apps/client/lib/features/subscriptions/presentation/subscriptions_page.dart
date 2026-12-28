import 'package:material_ui/material_ui.dart';

import '../../../app/app_theme.dart';
import '../../../app/client_page.dart';
import '../../home/application/native_vpn_controller.dart';
import '../../home/application/windows_proxy_controller.dart';
import '../../home/domain/node_measurement.dart';
import '../application/subscriptions_controller.dart';
import '../domain/subscription_source.dart';

enum _SourceAction { edit, rename, remove }

String _manualLabel(SubscriptionSource source) {
  final number = source.id.replaceFirst('manual-', '');
  return '手动订阅 #$number';
}

String _errorMessage(ManualSourceError error) => switch (error) {
  ManualSourceError.invalidUrl => '请输入有效的 HTTPS 订阅地址',
  ManualSourceError.duplicate => '这个订阅地址已添加',
  ManualSourceError.missing => '找不到这条手动订阅',
};

class SubscriptionsPage extends StatefulWidget {
  const SubscriptionsPage({
    required this.controller,
    this.windows,
    this.native,
    super.key,
  });
  final NativeVpnController? native;

  final SubscriptionsController controller;
  final WindowsProxyController? windows;

  @override
  State<SubscriptionsPage> createState() => _SubscriptionsPageState();
}

class _SubscriptionsPageState extends State<SubscriptionsPage> {
  final TextEditingController _input = TextEditingController();
  bool _byScore = false;

  @override
  void dispose() {
    _input.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final windows = widget.windows;
    final native = widget.native;
    return ListenableBuilder(
      listenable: Listenable.merge([widget.controller, windows, native]),
      builder: (context, _) {
        final sources = widget.controller.sources;
        final manual = sources.reversed.where((s) => s.isManual).toList();
        final public = sources.where((s) => !s.isManual).toList();
        final controls = widget.controller;
        final failed = <String>{
          for (final source in sources)
            if (source.enabled &&
                (windows?.sourceStatuses[source.id]?.failures ?? 0) >= 3)
              source.id,
        };
        if (windows != null && _byScore) {
          int score(SubscriptionSource s) =>
              s.enabled ? windows.sourceStatuses[s.id]?.score ?? -1 : -2;
          for (final list in [manual, public]) {
            list.sort((a, b) {
              final order = score(b).compareTo(score(a));
              return order != 0 ? order : a.name.compareTo(b.name);
            });
          }
        }
        final enabled = public.where((s) => s.enabled).length;
        final any = sources.any((s) => s.enabled);
        final result = windows == null
            ? null
            : windows.grouped
            ? windows.background
            : windows.measurement;
        final running =
            windows != null &&
            (windows.initializingInSession ||
                (!windows.grouped && result!.busy && !windows.canInitialize));
        Widget row(SubscriptionSource source) => _SourceRow(
          key: ValueKey(source.id),
          source: source,
          status: source.enabled
              ? windows?.sourceStatuses[source.id] ??
                    native?.sourceStatuses[source.id]
              : null,
          allowRename:
              windows != null && controls is PreviewSubscriptionsController,
          onToggle: widget.controller.setEnabled,
          onAction: (action) => _manageSource(source, action),
        );
        return ClientPage(
          title: '订阅',
          action: windows == null
              ? native != null && native.canMeasure
                    ? TextButton.icon(
                        onPressed: any ? native.toggleMeasurement : null,
                        icon: Icon(
                          native.measuring ? Icons.stop : Icons.refresh_rounded,
                          size: 18,
                        ),
                        label: Text(native.measuring ? '取消' : '刷新测速'),
                      )
                    : null
              : Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    if (result?.stage == MeasurementStage.failed)
                      DetailButton('刷新失败', result?.message ?? '请重试'),
                    TextButton.icon(
                      onPressed: any && windows.canInitialize
                          ? windows.initializeNodes
                          : null,
                      icon: const Icon(Icons.refresh_rounded, size: 18),
                      label: Text(running ? '刷新中' : '刷新测速'),
                    ),
                  ],
                ),
          child: ListView(
            padding: const EdgeInsets.fromLTRB(20, 0, 20, 28),
            children: [
              Row(
                children: [
                  Expanded(
                    child: _SubscriptionInput(
                      controller: _input,
                      onSubmitted: _addSource,
                    ),
                  ),
                  const SizedBox(width: 10),
                  FilledButton(
                    onPressed: () => _addSource(_input.text),
                    child: const Text('添加'),
                  ),
                ],
              ),
              if (windows != null || public.isNotEmpty)
                Wrap(
                  spacing: 12,
                  crossAxisAlignment: WrapCrossAlignment.center,
                  children: [
                    if (public.isNotEmpty)
                      FilterChip(
                        label: const Text('公开源优先 CDN'),
                        tooltip: '仅内置公开来源使用 jsDelivr。关闭后只请求 GitHub。',
                        selected: controls.publicCdn,
                        onSelected: controls.setPublicCdn,
                      ),
                    if (windows != null) ...[
                      FilterChip(
                        label: const Text('质量优先'),
                        selected: _byScore,
                        onSelected: (v) => setState(() => _byScore = v),
                      ),
                      DropdownButton<int>(
                        underline: const SizedBox.shrink(),
                        value: windows.nodePolicy.minutes,
                        items: [
                          for (final minutes in [10, 25, 40])
                            DropdownMenuItem(
                              value: minutes,
                              child: Text('每 $minutes 分钟刷新'),
                            ),
                        ],
                        onChanged: (value) {
                          if (value != null) {
                            windows.updateNodePolicy(
                              windows.nodePolicy.change(refresh: value),
                            );
                          }
                        },
                      ),
                      if (failed.isNotEmpty &&
                          controls is PreviewSubscriptionsController)
                        TextButton(
                          onPressed: () async {
                            final accepted = await showDialog<bool>(
                              context: context,
                              builder: (ctx) => AlertDialog(
                                title: Text(
                                  '停用连续失败 3 次及以上的 ${failed.length} 个来源？',
                                ),
                                content: Text(
                                  sources
                                      .where((s) => failed.contains(s.id))
                                      .map((s) => s.name)
                                      .join('\n'),
                                ),
                                actions: [
                                  TextButton(
                                    onPressed: () => Navigator.pop(ctx),
                                    child: const Text('取消'),
                                  ),
                                  FilledButton(
                                    onPressed: () => Navigator.pop(ctx, true),
                                    child: const Text('停用'),
                                  ),
                                ],
                              ),
                            );
                            if (accepted == true && mounted) {
                              controls.disableBatch({
                                for (final id in failed)
                                  if ((windows.sourceStatuses[id]?.failures ??
                                          0) >=
                                      3)
                                    id,
                              });
                            }
                          },
                          child: Text('停用异常来源 · ${failed.length}'),
                        ),
                    ],
                  ],
                ),
              if (windows != null && running)
                Padding(
                  padding: const EdgeInsets.only(top: 12),
                  child: ListenableBuilder(
                    listenable: windows.measurementProgress,
                    builder: (context, _) {
                      final progress = windows.grouped
                          ? windows.background
                          : windows.measurement;
                      return LinearProgressIndicator(
                        minHeight: 2,
                        value: progress.scanTotal > 0
                            ? progress.scanChecked / progress.scanTotal
                            : progress.total > 0
                            ? progress.completed / progress.total
                            : null,
                      );
                    },
                  ),
                ),
              if (manual.isNotEmpty) ...[
                const SizedBox(height: 20),
                SectionTitle('手动订阅', count: manual.length.toString()),
                ...manual.map(row),
              ],
              if (public.isNotEmpty) ...[
                const SizedBox(height: 20),
                SectionTitle(
                  '公开来源',
                  count: '$enabled / ${public.length}',
                  action: enabled == public.length
                      ? null
                      : TextButton(
                          onPressed: widget.controller.enablePublicSources,
                          child: const Text('全部启用'),
                        ),
                ),
                ...public.map(row),
              ],
            ],
          ),
        );
      },
    );
  }

  void _addSource(String value) {
    final error = widget.controller.addManualSource(value);
    if (error == null) {
      _input.clear();
    } else {
      ScaffoldMessenger.of(context)
          .showSnackBar(SnackBar(content: Text(_errorMessage(error))));
    }
  }

  Future<void> _manageSource(
    SubscriptionSource source,
    _SourceAction action,
  ) async {
    if (action == _SourceAction.rename) {
      var name = source.name;
      final accepted = await showDialog<bool>(
        context: context,
        builder: (ctx) => AlertDialog(
          title: const Text('重命名订阅'),
          content: TextFormField(
            initialValue: name,
            maxLength: 64,
            onChanged: (v) => name = v,
          ),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(ctx),
              child: const Text('取消'),
            ),
            FilledButton(
              onPressed: () => Navigator.pop(ctx, true),
              child: const Text('保存'),
            ),
          ],
        ),
      );
      final c = widget.controller;
      if (accepted == true && mounted && c is PreviewSubscriptionsController) {
        c.rename(source.id, name);
      }
      return;
    }
    if (action == _SourceAction.edit) {
      await showDialog<void>(
        context: context,
        builder: (_) => _EditSubscriptionDialog(
          source: source,
          controller: widget.controller,
        ),
      );
      return;
    }
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('删除手动订阅？'),
        content: Text(
          '删除 ${source.name} 的${_manualLabel(source)} 后，将停止从这个地址更新节点。',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context),
            child: const Text('取消'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('删除'),
          ),
        ],
      ),
    );
    if (mounted && confirmed == true) {
      widget.controller.removeManualSource(source.id);
    }
  }
}

class _SyncStatus extends StatelessWidget {
  final SourceSyncStatus? quality;
  const _SyncStatus({
    required this.quality,
    required this.updated,
    required this.failed,
    required this.next,
    required this.count,
  });

  final DateTime? updated;
  final DateTime? failed;
  final DateTime? next;
  final int count;

  String _time(DateTime date) {
    final local = date.toLocal();
    final hour = local.hour.toString().padLeft(2, '0');
    final minute = local.minute.toString().padLeft(2, '0');
    return '${local.month}月${local.day}日 $hour:$minute';
  }

  @override
  Widget build(BuildContext context) {
    final lastUpdated = updated;
    final lastFailure = failed;
    final hasFailed =
        lastFailure != null &&
        (lastUpdated == null || !lastFailure.isBefore(lastUpdated));
    final lines = [
      if (lastUpdated != null) '最近更新 ${_time(lastUpdated)} · $count 个节点',
      if (quality case final q? when q.count > 0) ...[
        q.description,
        if (q.tested > 0) '${q.passed}/${q.tested} 通过 · 共 ${q.count} 个节点',
        if (q.score != null) '评分 ${q.score}/100',
        if (q.reduced) '连续三轮抽测可用率低于 5%',
        if (q.reviewAt case final retry?) '复测 ${_time(retry)}',
      ],
      if (hasFailed)
        '刷新失败 ${_time(lastFailure)} · 连续 ${quality?.failures ?? 1} 次',
      if (hasFailed && quality?.advice != null) quality!.advice!,
      if (lastUpdated == null && !hasFailed && count == 0) '等待刷新',
      if (next case final due?)
        if (due.isAfter(DateTime.now()))
          '${hasFailed ? '下次重试' : '预计刷新'} ${_time(due)}'
        else if (hasFailed)
          '等待空闲重试',
    ];
    return Text(
      lines.join('\n'),
      style: TextStyle(
        color: hasFailed ? context.palette.warnInk : context.palette.mutedInk,
        fontSize: 13,
        height: 1.7,
      ),
    );
  }
}

class _EditSubscriptionDialog extends StatefulWidget {
  const _EditSubscriptionDialog({
    required this.source,
    required this.controller,
  });

  final SubscriptionSource source;
  final SubscriptionsController controller;

  @override
  State<_EditSubscriptionDialog> createState() =>
      _EditSubscriptionDialogState();
}

class _EditSubscriptionDialogState extends State<_EditSubscriptionDialog> {
  late final _input = TextEditingController(
    text: widget.source.subscriptionUrl,
  );
  String? _error;

  @override
  void dispose() {
    _input.dispose();
    super.dispose();
  }

  void _save(String url) {
    final error = widget.controller.updateManualSource(widget.source.id, url);
    if (error == null) {
      Navigator.pop(context);
    } else {
      setState(() => _error = _errorMessage(error));
    }
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
    title: const Text('编辑订阅地址'),
    content: SizedBox(
      width: 360,
      child: _SubscriptionInput(
        controller: _input,
        onSubmitted: _save,
        error: _error,
      ),
    ),
    actions: [
      TextButton(
        onPressed: () => Navigator.pop(context),
        child: const Text('取消'),
      ),
      FilledButton(
        onPressed: () => _save(_input.text),
        child: const Text('保存'),
      ),
    ],
  );
}

class _SubscriptionInput extends StatefulWidget {
  const _SubscriptionInput({
    required this.controller,
    required this.onSubmitted,
    this.error,
  });

  final TextEditingController controller;
  final ValueChanged<String> onSubmitted;
  final String? error;

  @override
  State<_SubscriptionInput> createState() => _SubscriptionInputState();
}

class _SubscriptionInputState extends State<_SubscriptionInput> {
  bool _hidden = true;

  @override
  void initState() {
    super.initState();
    widget.controller.addListener(_hideWhenEmpty);
  }

  void _hideWhenEmpty() {
    if (!_hidden && widget.controller.text.isEmpty) {
      setState(() => _hidden = true);
    }
  }

  @override
  void dispose() {
    widget.controller.removeListener(_hideWhenEmpty);
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final palette = context.palette;
    final border = OutlineInputBorder(
      borderRadius: controlRadius,
      borderSide: BorderSide(color: palette.line),
    );
    return TextField(
      controller: widget.controller,
      onSubmitted: widget.onSubmitted,
      textInputAction: TextInputAction.done,
      keyboardType: TextInputType.url,
      autocorrect: false,
      enableSuggestions: false,
      enableIMEPersonalizedLearning: false,
      obscureText: _hidden,
      decoration: InputDecoration(
        hintText: '粘贴订阅 URL',
        hintStyle: TextStyle(color: palette.mutedInk, fontSize: 13),
        errorText: widget.error,
        isDense: true,
        filled: true,
        fillColor: palette.surface,
        contentPadding: const EdgeInsets.symmetric(
          horizontal: 14,
          vertical: 13,
        ),
        border: border,
        enabledBorder: border,
        suffixIcon: IconButton(
          tooltip: _hidden ? '显示订阅地址' : '隐藏订阅地址',
          icon: Icon(
            _hidden ? Icons.visibility_outlined : Icons.visibility_off_outlined,
            size: 18,
          ),
          onPressed: () => setState(() => _hidden = !_hidden),
        ),
      ),
    );
  }
}

class _SourceRow extends StatelessWidget {
  const _SourceRow({
    required this.source,
    required this.status,
    required this.onToggle,
    required this.allowRename,
    required this.onAction,
    super.key,
  });
  final SubscriptionSource source;
  final SourceSyncStatus? status;
  final bool allowRename;
  final void Function(String, bool) onToggle;
  final ValueChanged<_SourceAction> onAction;

  void _details(BuildContext context) {
    final q = status;
    showDialog<void>(
      context: context,
      builder: (sheet) => AlertDialog(
        scrollable: true,
        title: Text(source.name),
        content: SizedBox(
          width: 340,
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            mainAxisSize: MainAxisSize.min,
            children: [
              Text(
                source.isManual
                    ? _manualLabel(source)
                    : source.publisherRepository,
                style: mono,
              ),
              if (!source.isManual)
                Text(
                  source.formatHint,
                  style: mono.copyWith(color: context.palette.mutedInk),
                ),
              if (source.enabled && q != null) ...[
                const Divider(height: 28),
                _SyncStatus(
                  quality: q,
                  updated: q.updated,
                  failed: q.failed,
                  next: q.next,
                  count: q.count,
                ),
              ],
            ],
          ),
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(sheet),
            child: const Text('关闭'),
          ),
        ],
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final p = context.palette;
    final q = status;
    final failed =
        q != null &&
        (q.failures > 0 ||
            q.failed != null &&
                (q.updated == null || !q.failed!.isBefore(q.updated!)));
    final wide = MediaQuery.sizeOf(context).width > 600;
    return Container(
      decoration: BoxDecoration(
        border: Border(bottom: BorderSide(color: p.line)),
      ),
      constraints: const BoxConstraints(minHeight: 58),
      child: Row(
        children: [
          Expanded(
            child: InkWell(
              onTap: () => _details(context),
              child: Padding(
                padding: const EdgeInsets.symmetric(vertical: 16),
                child: Row(
                  children: [
                    if (wide) ...[
                      Icon(
                        source.isManual ? Icons.link : Icons.rss_feed_rounded,
                        size: 17,
                        color: p.mutedInk,
                      ),
                      const SizedBox(width: 14),
                    ],
                    Expanded(
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          Text(
                            source.name,
                            overflow: TextOverflow.ellipsis,
                            maxLines: 1,
                            style: const TextStyle(
                              fontSize: 14,
                              fontWeight: FontWeight.w500,
                            ),
                          ),
                          if (q != null && q.count > 0) ...[
                            const SizedBox(height: 4),
                            Text(
                              q.description,
                              style: TextStyle(
                                color: q.reduced ? p.warnInk : p.mutedInk,
                                fontSize: 12,
                                height: 1.5,
                              ),
                            ),
                          ],
                        ],
                      ),
                    ),
                    if (failed) ...[
                      const SizedBox(width: 6),
                      const Icon(Icons.error_outline_rounded, size: 15),
                      const SizedBox(width: 5),
                      const Text('失败', style: TextStyle(fontSize: 12)),
                    ],
                    const SizedBox(width: 8),
                    Icon(
                      Icons.chevron_right_rounded,
                      size: 17,
                      color: p.mutedInk,
                    ),
                  ],
                ),
              ),
            ),
          ),
          if (source.isManual)
            PopupMenuButton<_SourceAction>(
              tooltip: '管理手动订阅',
              onSelected: onAction,
              itemBuilder: (_) => [
                if (allowRename)
                  const PopupMenuItem(
                    value: _SourceAction.rename,
                    child: Text('重命名'),
                  ),
                const PopupMenuItem(
                  value: _SourceAction.edit,
                  child: Text('编辑地址'),
                ),
                PopupMenuItem(value: _SourceAction.remove, child: Text('删除订阅')),
              ],
            ),
          const SizedBox(width: 10),
          Semantics(
            label: source.name,
            child: Switch(
              value: source.enabled,
              onChanged: (v) => onToggle(source.id, v),
            ),
          ),
        ],
      ),
    );
  }
}
