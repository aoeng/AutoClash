import 'package:material_ui/material_ui.dart';

import '../../../app/client_page.dart';
import '../../home/application/windows_proxy_controller.dart';
import '../application/windows_maintenance.dart';

class MaintenancePage extends StatefulWidget {
  const MaintenancePage(this.windows, this.service, {super.key});
  final WindowsProxyController windows;
  final WindowsMaintenance service;
  @override
  State<MaintenancePage> createState() => _MaintenancePageState();
}

class _MaintenancePageState extends State<MaintenancePage> {
  bool working = false;
  Future<bool> confirm(String title, String body, String action) async =>
      await showDialog<bool>(
        context: context,
        builder: (ctx) => AlertDialog(
          title: Text(title),
          content: Text(body),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(ctx, false),
              child: const Text('取消'),
            ),
            FilledButton(
              onPressed: () => Navigator.pop(ctx, true),
              child: Text(action),
            ),
          ],
        ),
      ) ??
      false;
  void notice(String text) {
    if (mounted) {
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(text)));
    }
  }

  Future<void> backup(bool save) async {
    setState(() => working = true);
    try {
      final service = widget.service;
      final path = await service.host.choose(save);
      if (path == null || !mounted) return;
      final pass = await showDialog<String>(
        context: context,
        builder: (_) => _PasswordDialog(save),
      );
      if (!mounted || pass == null) return;
      if (save) {
        if (widget.windows.rulePending) {
          notice('请等待规则确认后再备份');
          return;
        }
        final ok = await service.exportFile(path, pass);
        notice(ok ? '加密备份已保存' : '无法创建备份，请检查规则和订阅');
      } else {
        final preview = await service.preview(path, pass);
        if (!mounted) return;
        if (preview == null) {
          notice('密码错误、文件损坏或备份格式不支持');
          return;
        }
        final rules = (preview['rules'] as List)
            .where((r) => r['kind'] == 'user')
            .length;
        final manual = preview['sources'] as List;
        final enabled =
            (preview['public_ids'] as List).length +
            manual.where((s) => s['enabled'] == true).length;
        if (!await confirm(
              '替换当前配置？',
              '包含 $rules 条自定义规则、${manual.length} 个手动订阅，备份中有 $enabled 个来源已启用。恢复后会按当前目录匹配公开来源，并允许后台刷新。仅恢复可信备份。当前规则、来源和主题将被替换。',
              '确认恢复',
            ) ||
            !mounted) {
          return;
        }
        final ok = await service.restore(preview);
        notice(ok ? '配置已恢复，连接保持关闭' : '恢复未完成，请先停用连接并结束测速');
      }
    } on Object {
      notice(save ? '无法写入，请选择未使用的文件名并检查权限' : '无法读取或恢复此备份');
    } finally {
      if (mounted) setState(() => working = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final service = widget.service;
    final windows = widget.windows;
    return ClientPage(
      title: '备份与更新',
      width: 760,
      child: AnimatedBuilder(
        animation: Listenable.merge([windows, service]),
        builder: (_, child) => ListView(
          padding: const EdgeInsets.all(20),
          children: [
            const SectionTitle(
              '配置备份',
              action: DetailButton(
                '备份范围',
                '包含主题、规则、游戏地区、手动订阅地址及公开来源选择。不包含节点配置、测速历史和日志。',
              ),
            ),
            const SizedBox(height: 12),
            Wrap(
              spacing: 12,
              runSpacing: 8,
              children: [
                OutlinedButton.icon(
                  onPressed: working || windows.rulePending
                      ? null
                      : () => backup(true),
                  icon: const Icon(Icons.file_upload_outlined),
                  label: const Text('导出加密备份'),
                ),
                OutlinedButton.icon(
                  onPressed: working || !windows.canRestore
                      ? null
                      : () => backup(false),
                  icon: const Icon(Icons.restore),
                  label: const Text('从备份恢复'),
                ),
              ],
            ),
            if (working) const LinearProgressIndicator(),
            const SizedBox(height: 28),
            const SectionTitle('软件更新'),
            Padding(
              padding: const EdgeInsets.symmetric(vertical: 14),
              child: Wrap(
                alignment: WrapAlignment.spaceBetween,
                runSpacing: 8,
                spacing: 18,
                children: [
                  Text('AutoClash ${service.version}'),
                  Text(
                    service.configured ? service.label : '未配置更新源',
                    style: Theme.of(context).textTheme.bodySmall,
                  ),
                ],
              ),
            ),
            if (service.busy) const LinearProgressIndicator(),
            SwitchListTile(
              contentPadding: EdgeInsets.zero,
              title: const Text('自动更新'),
              secondary: const DetailButton(
                '自动更新',
                '启动时及每天检查已签名版本，在下次从托盘退出时安装。TUN 服务升级仍需管理员确认。',
              ),
              value: service.automatic && service.configured,
              onChanged: service.configured && !service.busy
                  ? service.setAutomatic
                  : null,
            ),
            Wrap(
              spacing: 12,
              children: [
                OutlinedButton(
                  onPressed: service.configured && !service.busy
                      ? service.check
                      : null,
                  child: const Text('检查更新'),
                ),
                if (service.phase == UpdatePhase.available)
                  FilledButton(
                    onPressed: service.download,
                    child: const Text('下载并校验'),
                  ),
                if (service.ready)
                  FilledButton(
                    onPressed: working || !windows.canRestore
                        ? null
                        : () async {
                            if (await confirm(
                                  '退出并安装？',
                                  '安装程序会替换客户端和随附的运行文件。已安装的后台服务需要单独升级。',
                                  '退出安装',
                                ) &&
                                mounted) {
                              if (!await service.quit()) notice('未能准备安装，请重试');
                            }
                          },
                    child: const Text('退出并安装'),
                  ),
              ],
            ),
            if (!windows.canRestore)
              const DetailButton('操作受限', '停用连接、结束测速并等待规则确认后可恢复或安装。'),
          ],
        ),
      ),
    );
  }
}

class _PasswordDialog extends StatefulWidget {
  const _PasswordDialog(this.save);
  final bool save;
  @override
  State<_PasswordDialog> createState() => _PasswordDialogState();
}

class _PasswordDialogState extends State<_PasswordDialog> {
  final form = GlobalKey<FormState>();
  final first = TextEditingController();
  @override
  void dispose() {
    first.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
    title: Text(widget.save ? '设置备份密码' : '输入备份密码'),
    content: SingleChildScrollView(
      child: Form(
        key: form,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            if (widget.save) const Text('请妥善保存密码，遗失后无法恢复。'),
            TextFormField(
              controller: first,
              autofocus: true,
              obscureText: true,
              enableSuggestions: false,
              autocorrect: false,
              decoration: const InputDecoration(labelText: '密码'),
              validator: (value) =>
                  (value?.runes.length ?? 0) < 10 ? '请至少输入 10 个字符' : null,
            ),
            if (widget.save)
              TextFormField(
                obscureText: true,
                enableSuggestions: false,
                autocorrect: false,
                decoration: const InputDecoration(labelText: '确认密码'),
                validator: (value) => value != first.text ? '两次密码不一致' : null,
              ),
          ],
        ),
      ),
    ),
    actions: [
      TextButton(
        onPressed: () => Navigator.pop(context),
        child: const Text('取消'),
      ),
      FilledButton(
        onPressed: () {
          if (form.currentState!.validate()) Navigator.pop(context, first.text);
        },
        child: const Text('继续'),
      ),
    ],
  );
}
