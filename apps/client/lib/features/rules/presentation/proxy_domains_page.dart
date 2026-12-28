import 'package:material_ui/material_ui.dart';

import '../../../app/app_theme.dart';
import '../../../app/client_page.dart';
import '../application/rules_controller.dart';
import '../domain/proxy_domain_rule.dart';
import '../domain/rule_target.dart';
import 'rule_tools.dart';

class ProxyDomainsPage extends StatelessWidget {
  const ProxyDomainsPage({
    required this.controller,
    this.grouped = false,
    super.key,
  });

  final RulesController controller;
  final bool grouped;

  void _showDialog(
    BuildContext context, {
    ProxyDomainRule? rule,
    bool application = false,
    bool preview = false,
  }) {
    showDialog<void>(
      context: context,
      builder: (_) => _RuleDialog(
        controller: controller,
        grouped: grouped,
        original: rule,
        application: rule?.process != null || application,
        preview: preview,
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final narrow = MediaQuery.sizeOf(context).width < 440;
    final largeText = MediaQuery.textScalerOf(context).scale(14) > 18;
    return ClientPage(
      title: '分流规则',
      action: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          if (narrow && largeText)
            IconButton(
              tooltip: '命中预览',
              icon: const Icon(Icons.search_rounded),
              onPressed: () => _showDialog(context, preview: true),
            )
          else
            TextButton.icon(
              icon: const Icon(Icons.search_rounded, size: 18),
              label: const Text('命中预览'),
              onPressed: () => _showDialog(context, preview: true),
            ),
          if (narrow) RuleTools(controller, grouped),
        ],
      ),
      child: ListenableBuilder(
        listenable: controller,
        builder: (context, _) {
          final rules = controller.rules;
          final users = rules
              .where((rule) => rule.kind == RuleKind.user)
              .toList(growable: false);
          final builtins = rules
              .where((rule) => rule.kind == RuleKind.builtin)
              .toList(growable: false);
          return ListView(
            padding: const EdgeInsets.fromLTRB(20, 6, 20, 24),
            children: [
              Wrap(
                spacing: 8,
                runSpacing: 8,
                children: [
                  FilledButton.icon(
                    icon: const Icon(Icons.add, size: 17),
                    onPressed: () => _showDialog(context),
                    label: const Text('域名或 IP'),
                  ),
                  if (grouped)
                    OutlinedButton.icon(
                      icon: const Icon(Icons.add, size: 17),
                      onPressed: () => _showDialog(context, application: true),
                      label: const Text('应用规则'),
                    ),
                  if (!narrow) RuleTools(controller, grouped),
                ],
              ),
              const SizedBox(height: 18),
              if (users.isNotEmpty)
                _RulesCard(
                  title: '我的规则',
                  rules: users,
                  controller: controller,
                  grouped: grouped,
                  onEdit: (rule) => _showDialog(context, rule: rule),
                ),
              if (users.isNotEmpty) const SizedBox(height: 20),
              _RulesCard(
                title: '内置规则',
                rules: builtins,
                controller: controller,
                grouped: grouped,
              ),
            ],
          );
        },
      ),
    );
  }
}

enum _Action { edit, up, down, delete }

class _RulesCard extends StatelessWidget {
  const _RulesCard({
    required this.title,
    required this.rules,
    required this.controller,
    required this.grouped,
    this.onEdit,
  });
  final String title;
  final List<ProxyDomainRule> rules;
  final RulesController controller;
  final bool grouped;
  final ValueChanged<ProxyDomainRule>? onEdit;

  @override
  Widget build(BuildContext context) {
    return Column(
      children: [
        SectionTitle(title, count: rules.length.toString()),
        for (var i = 0; i < rules.length; i++) ...[
          _row(context, i),
          const Divider(),
        ],
      ],
    );
  }

  Widget _row(BuildContext context, int index) {
    final rule = rules[index];
    final palette = context.palette;
    final inactive = !grouped && rule.requiresTun;
    final editable = onEdit != null && !inactive;
    final wide = MediaQuery.sizeOf(context).width >= 640;
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 4),
      child: Row(
        children: [
          Expanded(
            child: InkWell(
              onTap: () => showDialog<void>(
                context: context,
                builder: (sheet) => AlertDialog(
                  title: Text(rule.title),
                  scrollable: true,
                  content: Text(rule.description),
                  actions: [
                    TextButton(
                      onPressed: () => Navigator.pop(sheet),
                      child: const Text('关闭'),
                    ),
                  ],
                ),
              ),
              child: Padding(
                padding: const EdgeInsets.symmetric(vertical: 14),
                child: Row(
                  children: [
                    Expanded(
                      child: Text(
                        rule.title,
                        style: mono.copyWith(fontSize: 14),
                        overflow: TextOverflow.ellipsis,
                      ),
                    ),
                    if (wide) ...[
                      SizedBox(
                        width: 84,
                        child: Text(
                          rule.isGfwList
                              ? '域名列表'
                              : rule.domain.isEmpty
                              ? ''
                              : rule.scope.label,
                          style: TextStyle(
                            fontSize: 12,
                            color: palette.mutedInk,
                          ),
                        ),
                      ),
                      SizedBox(
                        width: 76,
                        child: Text(
                          rule.transport.name.toUpperCase(),
                          style: mono.copyWith(
                            fontSize: 12,
                            color: palette.mutedInk,
                          ),
                        ),
                      ),
                    ],
                    if (wide || inactive || rule.group != ProxyGroup.proxy)
                      SizedBox(
                        width: wide ? 98 : 64,
                        child: Text(
                          inactive ? '仅 TUN' : rule.group.label,
                          style: TextStyle(
                            fontSize: 12,
                            color: palette.mutedInk,
                          ),
                        ),
                      ),
                  ],
                ),
              ),
            ),
          ),

          if (onEdit != null)
            PopupMenuButton<_Action>(
              tooltip: '管理规则',
              onSelected: (action) {
                switch (action) {
                  case _Action.edit:
                    onEdit!(rule);
                  case _Action.up:
                    controller.moveRule(rule, index - 1);
                  case _Action.down:
                    controller.moveRule(rule, index + 1);
                  case _Action.delete:
                    controller.deleteRule(rule);
                }
              },
              itemBuilder: (_) => [
                if (editable)
                  const PopupMenuItem(value: _Action.edit, child: Text('编辑')),
                if (index > 0)
                  const PopupMenuItem(value: _Action.up, child: Text('上移')),
                if (index + 1 < rules.length)
                  const PopupMenuItem(value: _Action.down, child: Text('下移')),
                PopupMenuItem(
                  value: _Action.delete,
                  child: Text('删除', style: TextStyle(color: palette.error)),
                ),
              ],
            ),
          Switch(
            key: ObjectKey(rule),
            value: rule.enabled,
            onChanged: (enabled) => controller.toggleRule(rule, enabled),
          ),
        ],
      ),
    );
  }
}

class _RuleDialog extends StatefulWidget {
  const _RuleDialog({
    required this.controller,
    required this.grouped,
    required this.original,
    required this.application,
    required this.preview,
  });
  final RulesController controller;
  final ProxyDomainRule? original;
  final bool grouped;
  final bool application;
  final bool preview;

  @override
  State<_RuleDialog> createState() => _RuleDialogState();
}

class _RuleDialogState extends State<_RuleDialog> {
  late final _domain = TextEditingController(text: widget.original?.domain);
  late final _process = TextEditingController(text: widget.original?.process);
  late final _port = TextEditingController(
    text: widget.original?.port?.toString(),
  );
  late ProxyGroup _group =
      widget.original?.group ??
      (widget.application ? ProxyGroup.game : ProxyGroup.proxy);
  late RuleScope _scope = widget.original?.scope ?? RuleScope.exact;
  late RuleTransport _transport =
      widget.original?.transport ??
      (widget.preview ? RuleTransport.tcp : RuleTransport.any);
  String? _error;
  String? _result;

  @override
  void dispose() {
    _domain.dispose();
    _process.dispose();
    _port.dispose();
    super.dispose();
  }

  void _clear() {
    if (_error == null && _result == null) return;
    setState(() {
      _error = null;
      _result = null;
    });
  }

  void _invalid(String message) {
    setState(() {
      _error = message;
      _result = null;
    });
  }

  void _submit() {
    final process = _process.text.trim().toLowerCase();
    final domain = _domain.text.trim();
    final portText = _port.text.trim();
    final port = int.tryParse(portText, radix: 10);
    if (portText.isNotEmpty && (port == null || port < 1 || port > 65535)) {
      _invalid('端口须为 1 到 65535');
      return;
    }
    if ((widget.application || process.isNotEmpty) &&
        !validProcessName(process)) {
      _invalid('请输入以 .exe 结尾的文件名');
      return;
    }
    if (widget.preview) {
      final normalized = normalizeUserRule(domain, RuleScope.exact);
      if (normalized == null ||
          normalized.scope == RuleScope.subdomains ||
          domain.contains('/')) {
        _invalid('请输入具体域名或单个 IP 地址');
        return;
      }
      final target = RuleTarget(
        host: normalized.domain.split('/').first,
        process: process,
        transport: _transport,
        port: port,
      );
      final rules = widget.controller.rules;
      final match = target.preview(rules, grouped: widget.grouped);
      final rule = match.rule;
      setState(() {
        _error = null;
        if (rule == null) {
          _result = match.local ? '本地网络 · 直连' : '未命中 · 直连';
        } else {
          final section = rule.kind == RuleKind.user ? '我的规则' : '内置规则';
          final position =
              rules.where((r) => r.kind == rule.kind).toList().indexOf(rule) +
              1;
          _result =
              '$section第 $position 条 · ${rule.title}\n${rule.description}\n该组无可用节点时直连';
        }
      });
      return;
    }
    final draft = ProxyDomainRule(
      domain: domain,
      kind: RuleKind.user,
      enabled: true,
      scope: _scope,
      group: _group,
      process: widget.application ? process : null,
      transport: _transport,
      port: port,
    );
    if (!widget.controller.saveRule(draft, original: widget.original)) {
      _invalid('请检查目标格式或是否已有相同匹配条件');
      return;
    }
    Navigator.of(context).pop();
  }

  @override
  Widget build(BuildContext context) {
    final preview = widget.preview;
    final application = widget.application || preview && widget.grouped;
    final title = preview
        ? '命中预览'
        : widget.original != null
        ? '编辑规则'
        : widget.application
        ? '添加应用规则'
        : '添加目标规则';
    return AlertDialog(
      title: Text(title),
      scrollable: true,
      content: SizedBox(
        width: 340,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            if (application)
              TextField(
                controller: _process,
                autofocus: widget.application,
                onChanged: (_) => _clear(),
                decoration: InputDecoration(
                  labelText: preview ? '可执行文件名（可选）' : '可执行文件名',
                  hintText: 'game.exe',
                ),
              ),
            TextField(
              controller: _domain,
              autofocus: !widget.application,
              onChanged: (_) => _clear(),
              decoration: InputDecoration(
                labelText: preview
                    ? '目标域名或 IP'
                    : widget.application
                    ? '域名、IP 或网段（可选）'
                    : '域名、IP 或网段',
                hintText: preview
                    ? 'play.example.com'
                    : '*.example.com 或 203.0.113.0/24',
              ),
            ),
            if (application)
              TextField(
                controller: _port,
                keyboardType: TextInputType.number,
                onChanged: (_) => _clear(),
                decoration: const InputDecoration(labelText: '目标端口（可选）'),
              ),
            const SizedBox(height: 10),
            Wrap(
              spacing: 14,
              children: [
                if (!preview)
                  DropdownButton<RuleScope>(
                    value: _scope,
                    items: [
                      for (final value in RuleScope.values)
                        DropdownMenuItem(
                          value: value,
                          child: Text(value.label),
                        ),
                    ],
                    onChanged: (value) {
                      if (value != null) {
                        setState(() {
                          _scope = value;
                          _error = null;
                        });
                      }
                    },
                  ),
                if (application)
                  DropdownButton<RuleTransport>(
                    value: _transport,
                    items: [
                      for (final value in RuleTransport.values)
                        if (!preview || value != RuleTransport.any)
                          DropdownMenuItem(
                            value: value,
                            child: Text(
                              value == RuleTransport.any
                                  ? 'TCP 和 UDP'
                                  : value.name.toUpperCase(),
                            ),
                          ),
                    ],
                    onChanged: (value) {
                      if (value != null) {
                        setState(() {
                          _transport = value;
                          _result = null;
                          _error = null;
                        });
                      }
                    },
                  ),
                if (!preview && widget.grouped)
                  DropdownButton<ProxyGroup>(
                    value: _group,
                    items: [
                      for (final value in ProxyGroup.values)
                        DropdownMenuItem(
                          value: value,
                          child: Text(value.label),
                        ),
                    ],
                    onChanged: (value) {
                      if (value != null) setState(() => _group = value);
                    },
                  ),
              ],
            ),
            if (_error case final message?)
              Text(message, style: TextStyle(color: context.palette.error)),
            if (_result case final message?)
              Padding(
                padding: const EdgeInsets.only(top: 12),
                child: Text(
                  message,
                  style: TextStyle(color: context.palette.link, fontSize: 14),
                ),
              ),
          ],
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.of(context).pop(),
          child: Text(preview ? '关闭' : '取消'),
        ),
        FilledButton(onPressed: _submit, child: Text(preview ? '预览' : '保存')),
      ],
    );
  }
}
