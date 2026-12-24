import 'package:material_ui/material_ui.dart';

import '../../../../app/app_theme.dart';
import '../../domain/vpn_snapshot.dart';

class PreviewStateBar extends StatelessWidget {
  const PreviewStateBar({
    required this.current,
    required this.onSelected,
    super.key,
  });

  final VpnPhase current;
  final ValueChanged<VpnPhase> onSelected;

  static const _options = <(VpnPhase, String)>[
    (VpnPhase.preview, '预览'),
    (VpnPhase.stopped, '关闭'),
    (VpnPhase.connecting, '连接中'),
    (VpnPhase.running, '已连接'),
    (VpnPhase.noNodes, '无节点'),
    (VpnPhase.failed, '失败'),
  ];

  @override
  Widget build(BuildContext context) {
    final palette = context.palette;
    return Container(
      width: double.infinity,
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(
        color: palette.warnBg,
        borderRadius: BorderRadius.circular(14),
        border: Border.all(color: palette.warnInk.withValues(alpha: 0.35)),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(Icons.science_outlined, color: palette.warnInk, size: 16),
              const SizedBox(width: 7),
              Text(
                '状态预览 · 开发调试',
                style: TextStyle(
                  color: palette.warnInk,
                  fontSize: 12,
                  fontWeight: FontWeight.w700,
                ),
              ),
            ],
          ),
          const SizedBox(height: 10),
          Wrap(
            spacing: 8,
            runSpacing: 8,
            children: [
              for (final option in _options)
                _PhasePill(
                  label: option.$2,
                  selected: current == option.$1,
                  palette: palette,
                  onTap: () => onSelected(option.$1),
                ),
            ],
          ),
        ],
      ),
    );
  }
}

class _PhasePill extends StatelessWidget {
  const _PhasePill({
    required this.label,
    required this.selected,
    required this.palette,
    required this.onTap,
  });

  final String label;
  final bool selected;
  final AppPalette palette;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    return InkWell(
      onTap: onTap,
      borderRadius: BorderRadius.circular(20),
      child: Container(
        padding: const EdgeInsets.symmetric(horizontal: 11, vertical: 7),
        decoration: BoxDecoration(
          color: selected ? palette.ink : palette.surface,
          borderRadius: BorderRadius.circular(20),
          border: Border.all(color: selected ? palette.ink : palette.line),
        ),
        child: Text(
          label,
          style: TextStyle(
            color: selected ? palette.page : palette.mutedInk,
            fontSize: 11,
            fontWeight: FontWeight.w700,
          ),
        ),
      ),
    );
  }
}
