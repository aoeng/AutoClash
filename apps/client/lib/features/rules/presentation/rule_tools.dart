import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';

import '../application/rule_exchange.dart';
import '../application/rules_controller.dart';

class RuleTools extends StatelessWidget {
  const RuleTools(this.controller, this.grouped, {super.key});
  final RulesController controller;
  final bool grouped;

  @override
  Widget build(BuildContext context) => PopupMenuButton<String>(
    tooltip: '管理规则',
    onSelected: (choice) => _open(context, choice),
    itemBuilder: (_) => const [
      PopupMenuItem(value: 'check', child: Text('检查规则冲突')),
      PopupMenuItem(value: 'import', child: Text('导入规则')),
      PopupMenuItem(value: 'export', child: Text('导出我的规则')),
    ],
  );

  Future<void> _open(BuildContext context, String choice) async {
    if (choice == 'check') {
      final issues = shadowedRules(controller.rules, grouped);
      await showDialog<void>(
        context: context,
        builder: (ctx) => AlertDialog(
          title: const Text('规则覆盖检查'),
          content: SingleChildScrollView(
            child: Text(
              issues.isEmpty ? '未发现被前序规则完全覆盖的条目' : issues.join('\n\n'),
            ),
          ),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(ctx),
              child: const Text('关闭'),
            ),
          ],
        ),
      );
      return;
    }
    final importing = choice == 'import';
    var text = importing ? '' : exportUserRules(controller.rules);
    String? error;
    await showDialog<void>(
      context: context,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, refresh) => AlertDialog(
          title: Text(importing ? '追加用户规则' : '导出用户规则'),
          content: SizedBox(
            width: 470,
            child: TextFormField(
              initialValue: text,
              readOnly: !importing,
              minLines: 3,
              maxLines: 9,
              decoration: InputDecoration(
                hintText: '粘贴 AutoClash 规则 JSON',
                errorText: error,
              ),
              onChanged: (s) => text = s,
            ),
          ),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(ctx),
              child: const Text('关闭'),
            ),
            FilledButton(
              onPressed: () async {
                if (importing) {
                  try {
                    controller.restoreRules(
                      mergeUserRules(controller.rules, text),
                    );
                  } on Object {
                    refresh(() => error = '格式错误、规则重复或数量超限');
                    return;
                  }
                } else {
                  await Clipboard.setData(ClipboardData(text: text));
                }
                if (ctx.mounted) Navigator.pop(ctx);
              },
              child: Text(importing ? '导入' : '复制'),
            ),
          ],
        ),
      ),
    );
  }
}
