import 'package:material_ui/material_ui.dart';

import '../../../../app/app_theme.dart';
import '../../application/preview_session_runner.dart';
import '../../../subscriptions/application/subscriptions_controller.dart';

class PreviewRoundCard extends StatefulWidget {
  const PreviewRoundCard({
    required this.runner,
    required this.subscriptions,
    super.key,
  });

  final PreviewSessionRunner runner;
  final SubscriptionsController subscriptions;

  @override
  State<PreviewRoundCard> createState() => _PreviewRoundCardState();
}

class _PreviewRoundCardState extends State<PreviewRoundCard> {
  bool _running = false;
  SessionOutcome? _outcome;
  String? _error;

  @override
  Widget build(BuildContext context) {
    final palette = context.palette;
    return Container(
      width: double.infinity,
      padding: const EdgeInsets.all(14),
      decoration: BoxDecoration(
        color: palette.surface,
        borderRadius: BorderRadius.circular(14),
        border: Border.all(color: palette.line),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(Icons.radar_rounded, color: palette.link, size: 17),
              const SizedBox(width: 8),
              Text(
                '本机预览测速',
                style: TextStyle(
                  color: palette.ink,
                  fontSize: 13,
                  fontWeight: FontWeight.w700,
                ),
              ),
              const Spacer(),
              FilledButton(
                onPressed: _running ? null : _run,
                child: Text(_running ? '测速中…' : '运行测速'),
              ),
            ],
          ),
          const SizedBox(height: 6),
          Text(
            '导入已启用来源并跑一轮测速，结果仅用于本地预览，VPN 隧道未接入',
            style: TextStyle(color: palette.mutedInk, fontSize: 11),
          ),
          if (_running) ...[
            const SizedBox(height: 12),
            Row(
              children: [
                SizedBox(
                  width: 14,
                  height: 14,
                  child: CircularProgressIndicator(
                    strokeWidth: 2,
                    color: palette.link,
                  ),
                ),
                const SizedBox(width: 10),
                Text(
                  '正在导入来源并测速…',
                  style: TextStyle(color: palette.mutedInk, fontSize: 12),
                ),
              ],
            ),
          ] else if (_error != null) ...[
            const SizedBox(height: 10),
            Text(
              '测速失败：$_error',
              style: TextStyle(color: palette.error, fontSize: 12),
            ),
          ] else if (_outcome != null) ...[
            const SizedBox(height: 10),
            _RoundSummary(outcome: _outcome!, palette: palette),
          ],
        ],
      ),
    );
  }

  Future<void> _run() async {
    setState(() {
      _running = true;
      _outcome = null;
      _error = null;
    });

    final enabled = [
      for (final source in widget.subscriptions.sources)
        if (source.enabled) (id: source.id, url: source.subscriptionUrl),
    ];

    try {
      final outcome = await widget.runner.measure(enabled);
      if (!mounted) return;
      setState(() {
        _outcome = outcome;
        _running = false;
      });
    } catch (error) {
      if (!mounted) return;
      setState(() {
        _error = '$error';
        _running = false;
      });
    }
  }
}

class _RoundSummary extends StatelessWidget {
  const _RoundSummary({required this.outcome, required this.palette});

  final SessionOutcome outcome;
  final AppPalette palette;

  @override
  Widget build(BuildContext context) {
    final selected = outcome.selected;
    final details = selected == null
        ? '未找到可用节点，本轮全部直连'
        : '选中 ${selected.name} · ${selected.latencyLabel}';

    return Row(
      children: [
        Icon(
          selected == null
              ? Icons.public_off_outlined
              : Icons.check_circle_rounded,
          color: selected == null ? palette.warnInk : palette.link,
          size: 16,
        ),
        const SizedBox(width: 9),
        Expanded(
          child: Text(
            '$details · 共 ${outcome.nodes.length} 个节点',
            style: TextStyle(
              color: palette.ink,
              fontSize: 12,
              fontWeight: FontWeight.w600,
            ),
          ),
        ),
      ],
    );
  }
}
