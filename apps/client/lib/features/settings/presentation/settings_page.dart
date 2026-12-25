import 'package:material_ui/material_ui.dart';

import '../../rules/domain/proxy_domain_rule.dart';

import '../../../app/app_theme.dart';
import '../../../app/client_page.dart';
import '../../home/application/windows_host.dart';
import '../../home/application/windows_proxy_controller.dart';
import '../application/android_updates.dart';
import '../application/mac_settings.dart';
import '../application/windows_maintenance.dart';
import 'diagnostics_page.dart';
import 'maintenance_page.dart';

class SettingsPage extends StatefulWidget {
  const SettingsPage({
    required this.themeMode,
    required this.onThemeModeChanged,
    this.windowsProxy,
    super.key,
  });
  final ThemeMode themeMode;
  final ValueChanged<ThemeMode> onThemeModeChanged;
  final WindowsProxyController? windowsProxy;
  @override
  State<SettingsPage> createState() => _SettingsPageState();
}

class _SettingsPageState extends State<SettingsPage> {
  bool? _loginStartup;
  bool _savingLogin = false;
  bool _removing = false;

  Future<void> _removeProfile(MacSettings settings) async {
    if (_removing) return;
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('移除 AutoClash VPN 配置？'),
        content: const Text('将断开连接并关闭启动时自动连接。订阅和规则会保留，下次连接需要重新授权。'),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('取消'),
          ),
          TextButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('移除'),
          ),
        ],
      ),
    );
    if (!mounted || confirmed != true) return;
    setState(() => _removing = true);
    if (settings.autoConnect) settings.setAutoConnect(false);
    final removed = await settings.revoke();
    if (!mounted) return;
    setState(() => _removing = false);
    settings.notice(removed ? '已移除 VPN 配置' : '未能确认移除，请检查系统 VPN 设置');
  }

  Future<void> _syncLogin([bool? enabled]) async {
    if (_savingLogin) return;
    if (enabled != null) setState(() => _savingLogin = true);
    try {
      final saved = await widget.windowsProxy!.host.loginStartup(enabled);
      if (mounted) setState(() => _loginStartup = saved);
    } on Object {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: Text(enabled == null ? '无法读取开机启动设置' : '开机启动设置未保存'),
            action: SnackBarAction(
              label: '重试',
              onPressed: () {
                if (mounted) _syncLogin(enabled);
              },
            ),
          ),
        );
      }
    } finally {
      if (mounted && _savingLogin) setState(() => _savingLogin = false);
    }
  }

  @override
  void initState() {
    super.initState();
    if (widget.windowsProxy != null) _syncLogin();
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) widget.windowsProxy?.checkService();
    });
  }

  @override
  Widget build(BuildContext context) {
    final windows = widget.windowsProxy;
    final p = context.palette;
    return ClientPage(
      title: '设置',
      width: 760,
      child: ListView(
        padding: const EdgeInsets.fromLTRB(20, 0, 20, 24),
        children: [
          const SectionTitle('外观'),
          const SizedBox(height: 16),
          DecoratedBox(
            decoration: BoxDecoration(
              color: p.surface,
              borderRadius: controlRadius,
            ),
            child: Padding(
              padding: const EdgeInsets.all(4),
              child: Row(
                children: [
                  for (final (value, icon, title) in const [
                    (ThemeMode.system, Icons.brightness_auto_outlined, '跟随系统'),
                    (ThemeMode.light, Icons.light_mode_outlined, '浅色'),
                    (ThemeMode.dark, Icons.dark_mode_outlined, '暗色'),
                  ])
                    Expanded(
                      child: Semantics(
                        selected: widget.themeMode == value,
                        child: TextButton(
                          style: TextButton.styleFrom(
                            backgroundColor: widget.themeMode == value
                                ? p.ink
                                : null,
                            foregroundColor: widget.themeMode == value
                                ? p.page
                                : p.mutedInk,
                            minimumSize: const Size(0, 42),
                            padding: EdgeInsets.zero,
                            tapTargetSize: MaterialTapTargetSize.shrinkWrap,
                          ),
                          onPressed: () => widget.onThemeModeChanged(value),
                          child: Row(
                            mainAxisAlignment: MainAxisAlignment.center,
                            children: [
                              if (MediaQuery.sizeOf(context).width > 410) ...[
                                Icon(icon, size: 17),
                                const SizedBox(width: 8),
                              ],
                              Flexible(child: Text(title)),
                            ],
                          ),
                        ),
                      ),
                    ),
                ],
              ),
            ),
          ),
          if (AndroidUpdateScope.of(context) case final updates?) ...[
            const SizedBox(height: 24),
            const SectionTitle('软件更新'),
            if (updates.device case final info?)
              _Setting(
                icon: Icons.android_outlined,
                title: 'AutoClash ${info.version}+${info.build}',
                value: updates.abi,
                trailing: const SizedBox.shrink(),
              ),
            SwitchListTile(
              contentPadding: EdgeInsets.zero,
              secondary: const DetailButton(
                '自动更新',
                '启动时和运行期间每天检查并下载新版，安装需手动确认。可能使用移动数据。',
              ),
              title: const Text('自动更新'),
              value: updates.automatic,
              onChanged: updates.busy || updates.abi == null
                  ? null
                  : (value) => updates.configure(enable: value),
            ),
            SwitchListTile(
              contentPadding: EdgeInsets.zero,
              secondary: const Icon(Icons.science_outlined, size: 20),
              title: const Text('接收预览版'),
              value: updates.previews,
              onChanged: updates.busy || updates.abi == null
                  ? null
                  : (value) => updates.configure(includePreviews: value),
            ),
            if (updates.busy)
              LinearProgressIndicator(
                value: updates.phase == AndroidUpdatePhase.downloading
                    ? updates.progress / 100
                    : null,
              ),
            if (updates.label.isNotEmpty)
              Padding(
                padding: const EdgeInsets.symmetric(vertical: 12),
                child: Text(
                  updates.label,
                  style: Theme.of(context).textTheme.bodySmall,
                ),
              ),
            Wrap(
              spacing: 12,
              children: [
                OutlinedButton(
                  onPressed: updates.busy ||
                          (updates.abi == null && updates.device != null)
                      ? null
                      : updates.check,
                  child: const Text('检查更新'),
                ),
                if (updates.phase == AndroidUpdatePhase.available)
                  FilledButton(
                    onPressed: updates.busy ? null : updates.download,
                    child: Text(
                      '下载 ${(updates.next!.size / 1000000).toStringAsFixed(1)} MB',
                    ),
                  ),
                if (updates.ready)
                  FilledButton(
                    onPressed: updates.busy ? null : updates.install,
                    child: const Text('安装更新'),
                  ),
              ],
            ),
          ],
          if (MacSettingsScope.of(context) case final mac?) ...[
            if (mac.mode case final mode?) ...[
              const SizedBox(height: 24),
              const SectionTitle('连接模式'),
              SwitchListTile(
                contentPadding: EdgeInsets.zero,
                secondary: const Icon(Icons.language_outlined, size: 20),
                title: const Text('全流量 TUN'),
                subtitle: Text(
                  mac.canSwitch
                      ? (mode == MacMode.tun ? 'TUN' : '系统代理')
                      : '断开后可切换',
                ),
                value: mode == MacMode.tun,
                onChanged: mac.canSwitch
                    ? (value) => mac.setMode(value ? MacMode.tun : MacMode.proxy)
                    : null,
              ),
            ],
            const SizedBox(height: 24),
            const SectionTitle('启动'),
            if (mac.login case final login?) ...[
              SwitchListTile(
                contentPadding: EdgeInsets.zero,
                secondary: const Icon(Icons.power_settings_new, size: 20),
                title: const Text('登录时启动'),
                value: login,
                onChanged: mac.busy ? null : mac.syncLogin,
              ),
              const Divider(),
            ],
            SwitchListTile(
              contentPadding: EdgeInsets.zero,
              secondary: const Icon(Icons.visibility_off_outlined, size: 20),
              title: const Text('静默启动'),
              value: mac.silentStart,
              onChanged: mac.available ? mac.setSilentStart : null,
            ),
            const Divider(),
            SwitchListTile(
              contentPadding: EdgeInsets.zero,
              secondary: const Icon(Icons.bolt_outlined, size: 20),
              title: const Text('启动时自动连接'),
              value: mac.autoConnect,
              onChanged: mac.available && !_removing ? mac.setAutoConnect : null,
            ),
            if (mac.mode == null) ...[
              const SizedBox(height: 24),
              const SectionTitle('系统'),
              _Setting(
                icon: Icons.vpn_key_off_outlined,
                title: '移除 VPN 配置',
                onTap: _removing ? null : () => _removeProfile(mac),
              ),
            ],
          ],
          if (windows != null) ...[
            const SizedBox(height: 24),
            const SectionTitle('连接'),
            ListenableBuilder(
              listenable: windows,
              builder: (context, _) {
                final info = windows.service;
                return Column(
                  children: [
                    SwitchListTile(
                      contentPadding: EdgeInsets.zero,
                      secondary: const Icon(Icons.language_outlined, size: 20),
                      title: Row(
                        children: [
                          const Expanded(child: Text('全流量 TUN')),
                          if (!windows.useTun)
                            Text(
                              '系统代理',
                              style: TextStyle(color: p.mutedInk, fontSize: 13),
                            ),
                          if (!windows.canChangeMode)
                            const DetailButton('切换模式', '停用连接后可切换模式'),
                        ],
                      ),
                      value: windows.useTun,
                      onChanged: windows.canChangeMode
                          ? windows.setUseTun
                          : null,
                    ),
                    const Divider(),
                    _Setting(
                      icon: Icons.memory_outlined,
                      title: 'Windows TUN 服务',
                      value: info.label,
                      compactValue: switch (info.health) {
                        ServiceHealth.ready => '已就绪',
                        ServiceHealth.upgrade => '需要升级',
                        ServiceHealth.unavailable => '无法连接',
                        ServiceHealth.installing => '正在安装',
                        _ => info.label,
                      },
                      trailing: windows.canInstall
                          ? TextButton(
                              onPressed: () => _install(windows),
                              child: Text(switch (info.health) {
                                ServiceHealth.missing => '安装',
                                ServiceHealth.stopped => '修复',
                                _ => '升级',
                              }),
                            )
                          : IconButton(
                              tooltip: '检查服务',
                              icon: const Icon(Icons.refresh_rounded),
                              onPressed:
                                  windows.canChangeMode &&
                                      info.health != ServiceHealth.checking
                                  ? windows.checkService
                                  : null,
                            ),
                    ),
                    for (final group in ProxyGroup.values)
                      if (windows.useTun || group == ProxyGroup.proxy) ...[
                        const Divider(),
                        _Setting(
                          icon: switch (group) {
                            ProxyGroup.game => Icons.sports_esports_outlined,
                            ProxyGroup.proxy => Icons.public,
                            ProxyGroup.download => Icons.download_outlined,
                          },
                          title: '${group.label}优先地区',
                          value: windows.regionFor(group).isEmpty
                              ? '自动'
                              : windows.regionFor(group),
                          onTap: () => _pickRegion(windows, group),
                        ),
                      ],
                  ],
                );
              },
            ),
            const SizedBox(height: 24),
            const SectionTitle('启动'),
            SwitchListTile(
              contentPadding: EdgeInsets.zero,
              secondary: const Icon(Icons.power_settings_new, size: 20),
              title: const Text('开机启动'),
              value: _loginStartup ?? false,
              onChanged: _loginStartup == null || _savingLogin
                  ? null
                  : _syncLogin,
            ),
            const Divider(),
            ListenableBuilder(
              listenable: windows,
              builder: (context, _) => Column(
                children: [
                  SwitchListTile(
                    contentPadding: EdgeInsets.zero,
                    secondary: const Icon(
                      Icons.visibility_off_outlined,
                      size: 20,
                    ),
                    title: const Text('静默启动'),
                    value: windows.silentStart,
                    onChanged: windows.setSilentStart,
                  ),
                  const Divider(),
                  SwitchListTile(
                    contentPadding: EdgeInsets.zero,
                    secondary: const Icon(Icons.bolt_outlined, size: 20),
                    title: const Text('启动时自动连接'),
                    value: windows.autoConnect,
                    onChanged: windows.setAutoConnect,
                  ),
                ],
              ),
            ),
            const SizedBox(height: 24),
            const SectionTitle('系统'),
            if (MaintenanceScope.of(context) case final service?) ...[
              _Setting(
                icon: Icons.backup_outlined,
                title: '备份与更新',
                value: service.ready ? service.label : service.version,
                onTap: () => _open(MaintenancePage(windows, service)),
              ),
              const Divider(),
            ],
            _Setting(
              icon: Icons.terminal_rounded,
              title: '诊断',
              onTap: () => _open(DiagnosticsPage(windows: windows)),
            ),
          ],
        ],
      ),
    );
  }

  Future<void> _install(WindowsProxyController windows) async {
    final ok = await windows.installService();
    if (!mounted) return;
    ScaffoldMessenger.of(context)
        .showSnackBar(SnackBar(content: Text(ok ? '服务已就绪' : '服务安装未完成')));
  }

  void _open(Widget page) {
    Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => page));
  }

  Future<void> _pickRegion(
    WindowsProxyController windows,
    ProxyGroup target,
  ) async {
    // Only the region picker needs the complete saved node inventory.
    await windows.loadMeasurementHistory(forRegions: true);
    if (!mounted) {
      windows.releaseMeasurementDetails();
      return;
    }
    final preferred = windows.regionFor(target);
    final regions = <String>{
      if (preferred.isNotEmpty) preferred,
      for (final node in windows.measurement.nodes)
        if (node.country case final String value when value.isNotEmpty) value,
      for (final group in windows.groups)
        for (final node in group.nodes)
          if (node.country.isNotEmpty && node.country != '地区未知') node.country,
      for (final node in windows.snapshot.nodes)
        if (node.country.isNotEmpty && node.country != '地区未知') node.country,
    }.toList()..sort();
    windows.releaseMeasurementDetails();
    final selected = await showModalBottomSheet<String>(
      context: context,
      builder: (sheet) => SafeArea(
        child: ListView(
          shrinkWrap: true,
          children: [
            ListTile(title: Text('${target.label}优先地区')),
            for (final region in ['', ...regions])
              ListTile(
                title: Text(region.isEmpty ? '自动选择' : region),
                trailing: region == preferred
                    ? const Icon(Icons.check_rounded)
                    : null,
                onTap: () => Navigator.pop(sheet, region),
              ),
          ],
        ),
      ),
    );
    if (mounted && selected != null) windows.setRegion(target, selected);
  }
}

class _Setting extends StatelessWidget {
  const _Setting({
    required this.icon,
    required this.title,
    this.value,
    this.compactValue,
    this.onTap,
    this.trailing,
  });
  final IconData icon;
  final String title;
  final String? value;
  final String? compactValue;
  final VoidCallback? onTap;
  final Widget? trailing;
  @override
  Widget build(BuildContext context) {
    final compact = compactValue != null &&
        (MediaQuery.sizeOf(context).width < 580 ||
            MediaQuery.textScalerOf(context).scale(14) > 18);
    return InkWell(
      onTap: onTap,
      child: ConstrainedBox(
        constraints: const BoxConstraints(minHeight: 60),
        child: Row(
          children: [
            Icon(icon, size: 20, color: context.palette.mutedInk),
            const SizedBox(width: 16),
            if (compact)
              Expanded(
                child: Tooltip(
                  message: value!,
                  child: Padding(
                    padding: const EdgeInsets.symmetric(vertical: 10),
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(title, style: const TextStyle(fontWeight: FontWeight.w500)),
                        const SizedBox(height: 3),
                        Text(
                          compactValue!,
                          style: TextStyle(color: context.palette.mutedInk, fontSize: 13),
                        ),
                      ],
                    ),
                  ),
                ),
              )
            else
              Expanded(
                flex: 3,
                child: Text(
                  title,
                  style: const TextStyle(fontWeight: FontWeight.w500),
                ),
              ),
            if (!compact && value != null)
              Expanded(
                flex: 2,
                child: Text(
                  value!,
                  textAlign: TextAlign.end,
                  style: TextStyle(color: context.palette.mutedInk, fontSize: 13),
                ),
              ),
            const SizedBox(width: 6),
            trailing ??
                Icon(
                  Icons.chevron_right_rounded,
                  size: 18,
                  color: context.palette.mutedInk,
                ),
          ],
        ),
      ),
    );
  }
}
