import 'package:material_ui/material_ui.dart';

import '../../../../app/app_theme.dart';
import '../../domain/vpn_snapshot.dart';

class DomainSuggestionList extends StatelessWidget {
  const DomainSuggestionList({
    required this.suggestions,
    required this.onProxy,
    this.onTemporary,
    super.key,
  });
  final List<DomainSuggestion> suggestions;
  final void Function(DomainSuggestion suggestion) onProxy;
  final ValueChanged<DomainSuggestion>? onTemporary;
  @override
  Widget build(BuildContext context) {
    final p = context.palette;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(
          '网络异常 · ${suggestions.length}',
          style: TextStyle(
            color: p.mutedInk,
            fontSize: 12,
            fontWeight: FontWeight.w600,
          ),
        ),
        const SizedBox(height: 6),
        for (final item in suggestions)
          Container(
            decoration: BoxDecoration(
              border: Border(bottom: BorderSide(color: p.line)),
            ),
            constraints: const BoxConstraints(minHeight: 48),
            child: Row(
              children: [
                Expanded(
                  child: Text(
                    item.host,
                    style: mono,
                    overflow: TextOverflow.ellipsis,
                  ),
                ),
                if (onTemporary != null && !item.proxied)
                  TextButton(
                    onPressed: () => onTemporary!(item),
                    child: const Text('30 分钟'),
                  ),
                if (item.proxied)
                  Text('已加入', style: TextStyle(color: p.mutedInk, fontSize: 13))
                else
                  TextButton(
                    onPressed: () => onProxy(item),
                    child: Text(onTemporary == null ? '代理' : '长期代理'),
                  ),
              ],
            ),
          ),
      ],
    );
  }
}
