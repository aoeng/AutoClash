import 'package:material_ui/material_ui.dart';

import '../../../../app/app_theme.dart';
import '../../domain/vpn_snapshot.dart';

enum NodeAction {
  subscriptions('管理订阅'),
  progress('查看进度'),
  browse('查看所有节点');

  const NodeAction(this.label);
  final String label;
}

class CurrentNodeCard extends StatelessWidget {
  const CurrentNodeCard({
    required this.snapshot,
    required this.action,
    required this.onAction,
    this.onRotate,
    super.key,
  });
  final VpnSnapshot snapshot;
  final NodeAction action;
  final VoidCallback? onAction;
  final VoidCallback? onRotate;

  @override
  Widget build(BuildContext context) {
    final p = context.palette;
    final node = snapshot.node;
    final show =
        node != null &&
        (snapshot.phase == VpnPhase.running ||
            snapshot.phase == VpnPhase.preview);
    final header = snapshot.phase == VpnPhase.preview
        ? '当前节点 · 示例数据'
        : !show
        ? '当前节点'
        : node.selectionKind == NodeSelectionKind.manual
        ? '当前节点 · 手动选择'
        : '当前节点 · 自动选择';
    return Material(
      color: p.surface,
      shape: RoundedRectangleBorder(
        side: BorderSide(color: p.line),
        borderRadius: BorderRadius.circular(12),
      ),
      clipBehavior: Clip.antiAlias,
      child: InkWell(
        onTap: onAction,
        child: Padding(
          padding: const EdgeInsets.fromLTRB(18, 14, 14, 14),
          child: Row(
            children: [
              Icon(Icons.hub_outlined, size: 21, color: p.mutedInk),
              const SizedBox(width: 14),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      header,
                      style: TextStyle(
                        fontSize: show ? 12 : 14,
                        color: show ? p.mutedInk : p.ink,
                        fontWeight: FontWeight.w600,
                      ),
                    ),
                    if (show) ...[
                      const SizedBox(height: 4),
                      Text(
                        node.name,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: const TextStyle(
                          fontSize: 15,
                          fontWeight: FontWeight.w600,
                        ),
                      ),
                      Text(
                        node.latencyLabel,
                        style: mono.copyWith(color: p.mutedInk, fontSize: 12),
                      ),
                    ],
                  ],
                ),
              ),
              if (onRotate != null)
                IconButton(
                  tooltip: '换一个节点',
                  icon: const Icon(Icons.swap_horiz_rounded),
                  onPressed: onRotate,
                ),
              const SizedBox(width: 8),
              Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Text(
                    action.label,
                    style: const TextStyle(
                      fontSize: 13,
                      fontWeight: FontWeight.w500,
                    ),
                  ),
                  const SizedBox(width: 6),
                  const Icon(Icons.arrow_forward_ios_rounded, size: 12),
                ],
              ),
            ],
          ),
        ),
      ),
    );
  }
}
