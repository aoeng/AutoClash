import 'dart:math' as math;

import 'package:material_ui/material_ui.dart';

import '../../../../app/app_theme.dart';
import '../../domain/vpn_snapshot.dart';

class ConnectSwitch extends StatelessWidget {
  const ConnectSwitch({
    required this.phase,
    this.onPressed,
    this.tunnel = false,
    super.key,
  });
  final VpnPhase phase;
  final VoidCallback? onPressed;
  final bool tunnel;

  @override
  Widget build(BuildContext context) {
    final p = context.palette;
    final active = phase == VpnPhase.running || phase == VpnPhase.noNodes;
    final waiting = phase == VpnPhase.connecting;
    final label = switch (phase) {
      VpnPhase.running || VpnPhase.noNodes => tunnel ? '停用 TUN' : '停用系统代理',
      VpnPhase.connecting => '取消启用',
      _ => tunnel ? '启用 TUN' : '启用系统代理',
    };
    final extent = MediaQuery.sizeOf(context).height < 590 ? 190.0 : 260.0;
    final diameter = extent * .54;
    final button = Semantics(
      button: true,
      enabled: onPressed != null,
      toggled: active,
      label: onPressed == null ? 'VPN 连接开关' : label,
      child: AnimatedContainer(
        duration: const Duration(milliseconds: 200),
        width: diameter,
        height: diameter,
        decoration: BoxDecoration(
          color: active ? p.ink : p.surface,
          shape: BoxShape.circle,
          border: Border.all(color: active ? p.ink : p.line, width: 1.2),
        ),
        child: Material(
          type: MaterialType.transparency,
          child: InkWell(
            customBorder: const CircleBorder(),
            onTap: onPressed,
            child: Icon(
              Icons.power_settings_new_rounded,
              size: diameter * .4,
              color: active ? p.page : p.ink,
            ),
          ),
        ),
      ),
    );
    return SizedBox(
      height: extent,
      width: double.infinity,
      child: Stack(
        alignment: Alignment.center,
        children: [
          Positioned.fill(
            child: RepaintBoundary(
              child: CustomPaint(painter: _Dial(p, active)),
            ),
          ),
          if (waiting)
            SizedBox.square(
              dimension: extent * .67,
              child: CircularProgressIndicator(strokeWidth: 2, color: p.ink),
            ),
          if (onPressed == null)
            button
          else
            Tooltip(message: label, child: button),
        ],
      ),
    );
  }
}

class _Dial extends CustomPainter {
  const _Dial(this.palette, this.active);
  final AppPalette palette;
  final bool active;

  @override
  void paint(Canvas canvas, Size size) {
    final c = size.center(Offset.zero);
    final r = math.min(size.height, size.width) * .423;
    final paint = Paint()..strokeCap = StrokeCap.round;
    // Fade the registration grid at both edges and leave the dial clear.
    for (var ix = 0; ix * 16 < c.dx; ix++) {
      for (var iy = 0; iy * 16 < c.dy; iy++) {
        final x = ix * 16.0, y = iy * 16.0;
        if (x * x + y * y < (r + 14) * (r + 14)) continue;
        final fade = (1 - math.pow(x / c.dx, 2)) * (1 - math.pow(y / c.dy, 2));
        paint.color = palette.ink.withValues(alpha: .23 * fade);
        for (final sx in <double>[1, if (ix != 0) -1]) {
          for (final sy in <double>[1, if (iy != 0) -1]) {
            canvas.drawCircle(c + Offset(x * sx, y * sy), .95, paint);
          }
        }
      }
    }
    canvas.save();
    canvas.translate(c.dx, c.dy);
    paint
      ..style = PaintingStyle.stroke
      ..strokeWidth = 1
      ..color = palette.line;
    canvas.drawCircle(Offset.zero, r * .79, paint);
    canvas.drawCircle(Offset.zero, r * .84, paint);
    for (var i = 0; i < 120; i++) {
      final major = i % 10 == 0;
      final length = major
          ? .128
          : i % 5 == 0
          ? 0.09
          : .045;
      paint
        ..color = active || major
            ? palette.ink
            : palette.ink.withValues(alpha: i % 5 == 0 ? 0.55 : .30)
        ..strokeWidth = major ? 1.8 : 1;
      canvas.drawLine(
        Offset(0, -r * .90),
        Offset(0, -r * (.90 + length)),
        paint,
      );
      canvas.rotate(math.pi / 60);
    }
    paint
      ..color = palette.ink
      ..style = PaintingStyle.fill;
    for (var i = 0; i < 4; i++) {
      canvas.drawPath(
        Path()
          ..moveTo(0, -r * 1.07)
          ..lineTo(-3, -r * 1.115)
          ..lineTo(3, -r * 1.115)
          ..close(),
        paint,
      );
      canvas.rotate(math.pi / 2);
    }
    canvas.restore();
  }

  @override
  bool shouldRepaint(_Dial old) =>
      old.palette != palette || old.active != active;
}
