import 'package:material_ui/material_ui.dart';

import '../../../../app/app_theme.dart';

enum ClientSection {
  home('首页', Icons.power_settings_new_rounded),
  nodes('节点', Icons.hub_outlined),
  subscriptions('订阅', Icons.rss_feed_rounded),
  rules('规则', Icons.alt_route_rounded),
  settings('设置', Icons.settings_outlined);

  const ClientSection(this.label, this.icon);
  final String label;
  final IconData icon;
}

class ClientShell extends StatefulWidget {
  const ClientShell({
    required this.navigation,
    required this.builder,
    required this.toggleTheme,
    required this.openSettings,
    super.key,
  });
  final bool navigation;
  final Widget Function(ClientSection, ValueChanged<ClientSection>) builder;
  final VoidCallback toggleTheme, openSettings;

  @override
  State<ClientShell> createState() => ClientShellState();
}

class ClientShellState extends State<ClientShell> {
  ClientSection current = ClientSection.home;

  /// A tray shortcut targets the existing tab. Keep pending dialogs intact.
  void openNodes() {
    if (!widget.navigation) return;
    var blocked = false;
    Navigator.of(context).popUntil((route) {
      blocked = route is PopupRoute;
      return route.isFirst || blocked;
    });
    if (!blocked) select(ClientSection.nodes);
  }

  void select(ClientSection section) {
    if (section == current) return;
    FocusManager.instance.primaryFocus?.unfocus();
    setState(() => current = section);
  }

  @override
  Widget build(BuildContext context) {
    final p = context.palette;
    final dark = Theme.of(context).brightness == Brightness.dark;
    final mobile =
        MediaQuery.sizeOf(context).width < 810 ||
        MediaQuery.textScalerOf(context).scale(14) > 19;
    final nav = Row(
      mainAxisSize: mobile ? MainAxisSize.max : MainAxisSize.min,
      children: [
        for (final section in ClientSection.values.where(
          (s) => s != ClientSection.settings,
        ))
          if (mobile)
            Expanded(child: tab(section, true))
          else
            tab(section, false),
      ],
    );
    return PopScope(
      canPop: current == ClientSection.home,
      onPopInvokedWithResult: (popped, _) {
        if (!popped) select(ClientSection.home);
      },
      child: Scaffold(
        body: SafeArea(
          child: Column(
            children: [
              Container(
                alignment: Alignment.center,
                height: mobile ? 60 : 72,
                decoration: BoxDecoration(
                  border: Border(bottom: BorderSide(color: p.line)),
                ),
                child: ConstrainedBox(
                  constraints: const BoxConstraints(maxWidth: 1320),
                  child: Padding(
                    padding: EdgeInsets.symmetric(horizontal: mobile ? 14 : 32),
                    child: Stack(
                      alignment: Alignment.center,
                      children: [
                        Row(
                          children: [
                            InkWell(
                              onTap: () => select(ClientSection.home),
                              borderRadius: controlRadius,
                              child: Padding(
                                padding: const EdgeInsets.symmetric(
                                  vertical: 8,
                                  horizontal: 4,
                                ),
                                child: Row(
                                  mainAxisSize: MainAxisSize.min,
                                  children: [
                                    CustomPaint(
                                      size: const Size(32, 30),
                                      painter: _Mark(p.ink),
                                    ),
                                    if (MediaQuery.sizeOf(context).width >=
                                        340) ...[
                                      const SizedBox(width: 10),
                                      Text(
                                        'AUTOCLASH',
                                        textScaler: TextScaler.noScaling,
                                        style: TextStyle(
                                          fontWeight: FontWeight.w800,
                                          fontSize: 15,
                                          letterSpacing: 1.3,
                                          color: p.ink,
                                        ),
                                      ),
                                    ],
                                  ],
                                ),
                              ),
                            ),
                            const Spacer(),
                            IconButton(
                              onPressed: widget.toggleTheme,
                              tooltip: '切换明暗主题',
                              icon: Icon(
                                dark
                                    ? Icons.light_mode_outlined
                                    : Icons.dark_mode_outlined,
                              ),
                            ),
                            const SizedBox(width: 4),
                            IconButton(
                              isSelected: current == ClientSection.settings,
                              style: IconButton.styleFrom(
                                backgroundColor:
                                    current == ClientSection.settings
                                    ? p.surface
                                    : null,
                              ),
                              onPressed: widget.navigation
                                  ? () => select(ClientSection.settings)
                                  : widget.openSettings,
                              tooltip: '设置',
                              icon: const Icon(Icons.settings_outlined),
                            ),
                          ],
                        ),
                        if (widget.navigation && !mobile) nav,
                      ],
                    ),
                  ),
                ),
              ),
              Expanded(child: widget.builder(current, select)),
              if (widget.navigation &&
                  mobile &&
                  MediaQuery.viewInsetsOf(context).bottom == 0)
                Container(
                  height: 64,
                  decoration: BoxDecoration(
                    border: Border(top: BorderSide(color: p.line)),
                  ),
                  child: nav,
                ),
            ],
          ),
        ),
      ),
    );
  }

  Widget tab(ClientSection section, bool mobile) {
    final selected = section == current;
    final p = context.palette;
    final color = selected ? p.ink : p.mutedInk;
    return Semantics(
      selected: selected,
      button: true,
      child: InkWell(
        onTap: () => select(section),
        child: Container(
          width: mobile ? null : 96,
          alignment: Alignment.center,
          child: Stack(
            fit: StackFit.expand,
            alignment: Alignment.center,
            children: [
              Flex(
                direction: mobile ? Axis.vertical : Axis.horizontal,
                mainAxisAlignment: MainAxisAlignment.center,
                mainAxisSize: MainAxisSize.max,
                children: [
                  Icon(section.icon, size: mobile ? 20 : 17, color: color),
                  SizedBox(width: mobile ? 0 : 8, height: mobile ? 3 : 0),
                  Text(
                    section.label,
                    maxLines: 1,
                    style: TextStyle(
                      fontSize: mobile ? 11 : 14,
                      color: color,
                      fontWeight: selected ? FontWeight.w700 : FontWeight.w500,
                    ),
                  ),
                ],
              ),
              if (selected)
                Positioned(
                  bottom: mobile ? null : 0,
                  top: mobile ? 0 : null,
                  child: Container(
                    width: mobile ? 24 : 54,
                    height: 2,
                    color: color,
                  ),
                ),
            ],
          ),
        ),
      ),
    );
  }
}

// Single-colour version of the A / outbound arrow, rendered at device scale.
class _Mark extends CustomPainter {
  const _Mark(this.color);
  final Color color;
  @override
  void paint(Canvas canvas, Size size) {
    final path = Path()
      ..fillType = PathFillType.evenOdd
      ..moveTo(0, 28)
      ..lineTo(12, 2)
      ..lineTo(18, 2)
      ..lineTo(24, 15)
      ..lineTo(26, 13)
      ..lineTo(23, 10)
      ..lineTo(32, 10)
      ..lineTo(32, 19)
      ..lineTo(29, 16)
      ..lineTo(23.5, 21.5)
      ..lineTo(9.2, 21.5)
      ..lineTo(6.2, 28)
      ..close()
      ..moveTo(11.4, 16.5)
      ..lineTo(18.7, 16.5)
      ..lineTo(15, 8.3)
      ..close()
      ..moveTo(20.8, 23)
      ..lineTo(26.8, 23)
      ..lineTo(29.2, 28)
      ..lineTo(23.1, 28)
      ..close();
    canvas.drawPath(path, Paint()..color = color);
  }

  @override
  bool shouldRepaint(_Mark old) => old.color != color;
}
