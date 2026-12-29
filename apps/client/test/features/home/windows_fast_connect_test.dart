import 'dart:async';
import 'dart:io';

import 'package:autoclash/features/home/application/windows_host.dart';
import 'package:autoclash/features/home/application/windows_proxy_controller.dart';
import 'package:autoclash/features/rules/application/rules_controller.dart';
import 'package:autoclash/features/subscriptions/application/subscriptions_controller.dart';
import 'package:flutter_test/flutter_test.dart';

class _Input extends Fake implements IOSink {
  bool closed = false;

  @override
  Future<void> get done => Future.value();

  @override
  void writeln([Object? object = '']) {}

  @override
  Future<void> close() async {
    closed = true;
  }
}

class _OfflineProbe extends Fake implements Process {
  final input = _Input();

  @override
  IOSink get stdin => input;
  final output = StreamController<List<int>>();
  final exited = Completer<int>();
  int kills = 0;

  @override
  Stream<List<int>> get stdout => output.stream;

  @override
  Stream<List<int>> get stderr => const Stream.empty();

  @override
  Future<int> get exitCode => exited.future;

  @override
  bool kill([ProcessSignal signal = ProcessSignal.sigterm]) {
    kills++;
    return true;
  }
}

class _Host extends WindowsHost {
  final probe = _OfflineProbe();
  final opening = Completer<WindowsLink>();
  int starts = 0;

  @override
  Future<Process> openMeasurement() async => probe;

  @override
  Future<WindowsLink> open(bool tun) {
    starts++;
    return opening.future;
  }
}

void main() {
  late _Host host;
  late WindowsProxyController controller;
  late void Function() finish;

  Future<void> connectDuringProbe(WidgetTester tester) async {
    host = _Host();
    final rules = PreviewRulesController(initialRules: []);
    final sources = PreviewSubscriptionsController(initialSources: []);
    controller = WindowsProxyController(
      rules: rules,
      subscriptions: sources,
      host: host,
    );
    finish = () {
      controller.dispose();
      rules.dispose();
      sources.dispose();
    };
    controller.initializeNodes();
    await tester.pump();
    controller.toggle();
    await tester.pump();
    expect(host.probe.input.closed, isTrue);
    expect(host.starts, 0);
  }

  testWidgets('a stalled offline probe must exit before launch', (
    tester,
  ) async {
    await connectDuringProbe(tester);
    await host.probe.output.close();
    await tester.pump(const Duration(milliseconds: 499));
    expect(host.probe.kills, 0);
    await tester.pump(const Duration(milliseconds: 1));
    expect(host.probe.kills, 1);
    expect(host.starts, 0);
    host.probe.exited.complete(1);
    await tester.pump();
    expect(host.starts, 1);
    finish();
  });

  testWidgets('normal cancellation never forces termination', (tester) async {
    await connectDuringProbe(tester);
    await host.probe.output.close();
    host.probe.exited.complete(0);
    await tester.pump();
    await tester.pump(const Duration(seconds: 1));
    expect(host.probe.kills, 0);
    expect(host.starts, 1);
    finish();
  });

  testWidgets('canceling launch invalidates its termination timer', (
    tester,
  ) async {
    await connectDuringProbe(tester);
    controller.toggle();
    await tester.pump(const Duration(seconds: 1));
    await host.probe.output.close();
    host.probe.exited.complete(0);
    await tester.pump();
    expect(host.probe.kills, 0);
    expect(host.starts, 0);
    finish();
  });
}
