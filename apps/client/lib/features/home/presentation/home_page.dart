import 'package:material_ui/material_ui.dart';

import '../../../app/app_theme.dart';
import '../../../app/client_page.dart';
import '../../rules/presentation/proxy_domains_page.dart';
import '../../rules/application/rules_controller.dart';
import '../../settings/presentation/settings_page.dart';
import '../../settings/application/mac_settings.dart';
import '../../subscriptions/application/subscriptions_controller.dart';
import '../../subscriptions/presentation/subscriptions_page.dart';
import '../application/native_vpn_controller.dart';
import '../application/preview_session_runner.dart';
import '../application/service_health_controller.dart';
import '../application/vpn_controller.dart';
import '../application/windows_proxy_controller.dart';
import '../domain/vpn_snapshot.dart';
import 'nodes_page.dart';
import 'widgets/connect_switch.dart';
import 'widgets/current_node_card.dart';
import 'widgets/domain_suggestion_list.dart';
import 'widgets/home_top_bar.dart';
import 'widgets/live_rates.dart';
import '../../settings/presentation/diagnostics_page.dart';
import 'widgets/node_picker_sheet.dart';
import 'widgets/preview_round_card.dart';
import 'widgets/preview_state_bar.dart';
import 'widgets/status_copy.dart';

class HomePage extends StatelessWidget {
  const HomePage({
    required this.controller,
    required this.themeMode,
    required this.onThemeModeChanged,
    this.onPreviewPhase,
    this.serviceHealth,
    this.previewRunner,
    this.subscriptions,
    this.rules,
    this.windowsProxy,
    this.shellKey,
    super.key,
  });

  final VpnController controller;
  final ThemeMode themeMode;
  final ValueChanged<ThemeMode> onThemeModeChanged;
  final ValueChanged<VpnPhase>? onPreviewPhase;
  final ServiceHealthController? serviceHealth;
  final PreviewSessionRunner? previewRunner;
  final SubscriptionsController? subscriptions;
  final RulesController? rules;
  final WindowsProxyController? windowsProxy;
  final GlobalKey<ClientShellState>? shellKey;

  @override
  Widget build(BuildContext context) {
    final navigation = subscriptions != null && rules != null;
    return ClientShell(
      key: shellKey,
      navigation: navigation,
      toggleTheme: () => onThemeModeChanged(
        Theme.of(context).brightness == Brightness.dark
            ? ThemeMode.light
            : ThemeMode.dark,
      ),
      openSettings: () => _openSettings(context),
      builder: (section, select) => switch (section) {
        ClientSection.home => _dashboard(navigation ? select : null),
        ClientSection.nodes => NodesPage(
          openSubscriptions: () => select(ClientSection.subscriptions),
          controller: controller,
          windows: windowsProxy,
        ),
        ClientSection.rules => ProxyDomainsPage(
          controller: rules!,
          grouped: windowsProxy?.useTun == true,
        ),
        ClientSection.subscriptions => SubscriptionsPage(
          controller: subscriptions!,
          windows: windowsProxy,
          native: controller is NativeVpnController
              ? controller as NativeVpnController
              : null,
        ),
        ClientSection.settings => _settings(),
      },
    );
  }

  Widget _dashboard(ValueChanged<ClientSection>? select) {
    return AnimatedBuilder(
      animation: controller,
      builder: (context, _) {
        final snapshot = controller.snapshot;
        final native = controller is NativeVpnController;
        final action = _nodeAction();
        final macMode = MacSettingsScope.of(context)?.mode;
        final tun = windowsProxy?.useTun ?? (macMode == MacMode.tun);
        final status = connectionTitle(
          snapshot.phase,
          systemProxy:
              (windowsProxy != null && !tun) || macMode == MacMode.proxy,
          windowsTun: tun,
          nativeVpn: native,
          stopping:
              windowsProxy?.stopping == true ||
              (controller is NativeVpnController &&
                  (controller as NativeVpnController).stopping),
          recovering: windowsProxy?.recovering ?? false,
        );

        final p = context.palette;
        final compact = MediaQuery.sizeOf(context).height < 590;
        final canToggle =
            (native || windowsProxy != null) &&
            windowsProxy?.installing != true;
        return LayoutBuilder(
          builder: (context, box) => SingleChildScrollView(
            child: Align(
              alignment: Alignment.topCenter,
              child: ConstrainedBox(
                constraints: BoxConstraints(
                  minHeight: box.maxHeight,
                  maxWidth: 760,
                ),
                child: Padding(
                  padding: EdgeInsets.symmetric(
                    horizontal: 16,
                    vertical: compact ? 14 : 32,
                  ),
                  child: Column(
                    mainAxisAlignment: MainAxisAlignment.center,
                    children: [
                      if (serviceHealth != null)
                        _ServiceStatus(controller: serviceHealth!),
                      ConnectSwitch(
                        phase: snapshot.phase,
                        tunnel: tun || (native && macMode == null),
                        onPressed: canToggle ? controller.toggle : null,
                      ),
                      SizedBox(height: compact ? 8 : 20),
                      Row(
                        mainAxisAlignment: MainAxisAlignment.center,
                        children: [
                          Flexible(
                            child: Semantics(
                              liveRegion: true,
                              child: Text(
                                status,
                                textAlign: TextAlign.center,
                                style: TextStyle(
                                  color: p.ink,
                                  fontSize: compact ? 20 : 25,
                                  fontWeight: FontWeight.w600,
                                  letterSpacing: -.5,
                                ),
                              ),
                            ),
                          ),
                          if (snapshot.phase == VpnPhase.failed &&
                              snapshot.message != null)
                            if (windowsProxy == null)
                              DetailButton('连接详情', snapshot.message!)
                            else
                              IconButton(
                                tooltip: '本机诊断',
                                icon: const Icon(Icons.info_outline_rounded),
                                onPressed: () => Navigator.of(context).push(
                                  MaterialPageRoute<void>(
                                    builder: (_) =>
                                        DiagnosticsPage(windows: windowsProxy!),
                                  ),
                                ),
                              ),
                        ],
                      ),
                      if (windowsProxy != null &&
                          (snapshot.phase == VpnPhase.running ||
                              snapshot.phase == VpnPhase.noNodes)) ...[
                        const SizedBox(height: 10),
                        LiveRates(windowsProxy!),
                      ],
                      SizedBox(height: compact ? 20 : 34),
                      ConstrainedBox(
                        constraints: const BoxConstraints(maxWidth: 488),
                        child: Column(
                          children: [
                            CurrentNodeCard(
                              snapshot: snapshot,
                              action: action,
                              onRotate: snapshot.nodes.length > 1
                                  ? windowsProxy?.rotateNode
                                  : null,
                              onAction: () =>
                                  _openNodes(context, action, select),
                            ),
                            if (snapshot.suggestions.isNotEmpty ||
                                windowsProxy?.temporary.isNotEmpty == true) ...[
                              const SizedBox(height: 24),
                              if (windowsProxy != null)
                                ExpansionTile(
                                  title: Text(
                                    '分流 · ${snapshot.suggestions.length} 条建议',
                                  ),
                                  children: [
                                    for (final item
                                        in windowsProxy!.temporary.entries)
                                      ListTile(
                                        title: Text(
                                          item.key,
                                          overflow: TextOverflow.ellipsis,
                                        ),
                                        subtitle: Text(
                                          '临时代理至 ${TimeOfDay.fromDateTime(item.value).format(context)}',
                                        ),
                                        trailing: TextButton(
                                          onPressed: () =>
                                              windowsProxy!.temporaryRule(
                                                item.key,
                                                remove: true,
                                              ),
                                          child: const Text('撤销'),
                                        ),
                                      ),
                                    if (snapshot.suggestions.isNotEmpty)
                                      DomainSuggestionList(
                                        onTemporary:
                                            windowsProxy!.grouped &&
                                                snapshot.node != null
                                            ? (s) => windowsProxy!
                                                  .temporaryRule(s.host)
                                            : null,
                                        suggestions: snapshot.suggestions,
                                        onProxy: (s) =>
                                            _proxyDomain(context, s),
                                      ),
                                  ],
                                )
                              else
                                DomainSuggestionList(
                                  suggestions: snapshot.suggestions,
                                  onProxy: (s) => _proxyDomain(context, s),
                                ),
                            ],
                            if (previewRunner != null &&
                                subscriptions != null) ...[
                              const SizedBox(height: 20),
                              PreviewRoundCard(
                                runner: previewRunner!,
                                subscriptions: subscriptions!,
                              ),
                            ],
                            if (onPreviewPhase != null) ...[
                              const SizedBox(height: 14),
                              PreviewStateBar(
                                current: snapshot.phase,
                                onSelected: onPreviewPhase!,
                              ),
                            ],
                          ],
                        ),
                      ),
                    ],
                  ),
                ),
              ),
            ),
          ),
        );
      },
    );
  }

  SettingsPage _settings() => SettingsPage(
    themeMode: themeMode,
    onThemeModeChanged: onThemeModeChanged,
    windowsProxy: windowsProxy,
  );

  void _openSettings(BuildContext context) {
    Navigator.of(context)
        .push(MaterialPageRoute<void>(builder: (_) => _settings()));
  }

  NodeAction _nodeAction() {
    if (windowsProxy case final windows?) {
      if (windows.hasInitializedNodes) return NodeAction.browse;
      if (windows.initializingInSession ||
          windows.measurement.busy ||
          windows.background.busy) {
        return NodeAction.progress;
      }
    } else if (controller case final NativeVpnController native) {
      if (native.nodeCount > 0) return NodeAction.browse;
      if (native.measuring) return NodeAction.progress;
    } else if (controller.snapshot.nodes.isNotEmpty ||
        controller.snapshot.node != null) {
      return NodeAction.browse;
    }
    final vpn = controller;
    final sources =
        windowsProxy?.subscriptions ??
        (vpn is NativeVpnController ? vpn.subscriptions : subscriptions);
    return sources != null && !sources.sources.any((source) => source.enabled)
        ? NodeAction.subscriptions
        : NodeAction.browse;
  }

  Future<void> _openNodes(
    BuildContext context,
    NodeAction action,
    ValueChanged<ClientSection>? select,
  ) async {
    final windows = windowsProxy;
    final vpn = controller;
    if (action == NodeAction.subscriptions) {
      final sources =
          windows?.subscriptions ??
          (vpn is NativeVpnController ? vpn.subscriptions : subscriptions);
      if (sources != null && !sources.sources.any((source) => source.enabled)) {
        if (select != null) {
          select(ClientSection.subscriptions);
          return;
        }
        await Navigator.of(context).push(
          MaterialPageRoute<void>(
            builder: (_) =>
                SubscriptionsPage(controller: sources, windows: windows),
          ),
        );
        return;
      }
    }
    if (select != null) {
      select(ClientSection.nodes);
      return;
    }
    if (windows != null || vpn is NativeVpnController) {
      await Navigator.of(context).push(
        MaterialPageRoute<void>(
          builder: (_) => NodesPage(controller: controller, windows: windows),
        ),
      );
      return;
    }
    final snapshot = controller.snapshot;
    final selected = await showModalBottomSheet<ProxyNode>(
      context: context,
      backgroundColor: context.palette.surface,
      shape: const RoundedRectangleBorder(
        borderRadius: BorderRadius.vertical(top: Radius.circular(22)),
      ),
      builder: (sheetContext) => NodePickerSheet(
        nodes: snapshot.nodes,
        current: snapshot.node,
        onSelect: (node) => Navigator.pop(sheetContext, node),
      ),
    );
    if (selected != null) {
      controller.selectNode(selected);
    }
  }

  void _proxyDomain(BuildContext context, DomainSuggestion suggestion) {
    controller.proxyDomain(suggestion);
    if (windowsProxy != null) return;
    ScaffoldMessenger.of(context)
      ..hideCurrentSnackBar()
      ..showSnackBar(SnackBar(content: Text('已将 ${suggestion.host} 加入代理名单')));
  }
}

class _ServiceStatus extends StatelessWidget {
  const _ServiceStatus({required this.controller});

  final ServiceHealthController controller;

  @override
  Widget build(BuildContext context) {
    final palette = context.palette;
    return AnimatedBuilder(
      animation: controller,
      builder: (context, _) {
        final (label, icon, color) = switch (controller.state) {
          ServiceReachability.checking => (
            '正在连接本机服务…',
            Icons.sync_rounded,
            palette.mutedInk,
          ),
          ServiceReachability.offline => (
            '本机服务未运行 · 使用预览数据',
            Icons.cloud_off_outlined,
            palette.warnInk,
          ),
          ServiceReachability.previewReady => (
            '本机服务已连接 · VPN 隧道未接入',
            Icons.check_circle_outline_rounded,
            palette.link,
          ),
        };

        return Container(
          width: double.infinity,
          padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
          decoration: BoxDecoration(
            color: palette.surface,
            borderRadius: BorderRadius.circular(12),
            border: Border.all(color: palette.line),
          ),
          child: Row(
            children: [
              Icon(icon, color: color, size: 16),
              const SizedBox(width: 9),
              Expanded(
                child: Text(
                  label,
                  style: TextStyle(
                    color: palette.mutedInk,
                    fontSize: 12,
                    fontWeight: FontWeight.w600,
                  ),
                ),
              ),
              IconButton(
                onPressed: controller.refresh,
                tooltip: '重新检查本机服务',
                visualDensity: VisualDensity.compact,
                icon: Icon(
                  Icons.refresh_rounded,
                  color: palette.mutedInk,
                  size: 18,
                ),
              ),
            ],
          ),
        );
      },
    );
  }
}
