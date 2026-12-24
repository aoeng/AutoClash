import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../../../../app/app_theme.dart';
import '../../application/windows_proxy_controller.dart';
import '../../domain/session_rates.dart';

class LiveRates extends StatefulWidget {
  const LiveRates(this.controller, {super.key});
  final WindowsProxyController controller;
  @override
  State<LiveRates> createState() => _LiveRatesState();
}

class _LiveRatesState extends State<LiveRates> {
  late final Timer _tick;
  @override
  void initState() {
    super.initState();
    _tick = Timer.periodic(const Duration(seconds: 1), (_) {
      if (TickerMode.valuesOf(context).enabled) setState(() {});
    });
  }

  @override
  void dispose() {
    _tick.cancel();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => ValueListenableBuilder<SessionRates>(
    valueListenable: widget.controller.rates,
    builder: (context, sample, _) => DefaultTextStyle(
      style: mono.copyWith(color: context.palette.mutedInk, fontSize: 12),
      child: Wrap(
        alignment: WrapAlignment.center,
        spacing: 18,
        runSpacing: 6,
        children: [
          Text('↑ ${SessionRates.format(sample.up)}'),
          Text(SessionRates.duration(widget.controller.connectedSeconds)),
          Text('↓ ${SessionRates.format(sample.down)}'),
        ],
      ),
    ),
  );
}
