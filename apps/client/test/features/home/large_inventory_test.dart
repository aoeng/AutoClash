import 'dart:convert';

import 'package:autoclash/app/app_theme.dart';
import 'package:autoclash/features/home/domain/node_measurement.dart';
import 'package:autoclash/features/home/presentation/widgets/measurement_results.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

void main() {
  testWidgets('两万条节点只构建可见行，进度不清空搜索结果', (tester) async {
    final snapshot = await tester.runAsync(() async {
      final encoded = jsonEncode({
        'stage': 'preparing',
        'completed': 0,
        'total': 0,
        'scan_total': 20000,
        'scan_checked': 1024,
        'nodes': [
          for (var i = 0; i < 20000; i++)
            {
              'id': 'id$i',
              'name': 'fixture-$i',
              'protocol': 'vless',
              'sources': ['test'],
              'at': '2026-01-01T00:00:00Z',
              'latency_ms': 0,
              'status': 'queued',
            },
        ],
      });
      return MeasurementSnapshot.decode(
        await decodeWindowsEvent(encoded),
        const [],
      );
    });
    final rows = snapshot!.nodes;
    expect(rows, hasLength(20000));
    expect(snapshot.scanChecked, 1024);
    Widget page(Map<String, LiveProbe> tests) => MaterialApp(
      theme: buildLightTheme(),
      home: Scaffold(
        body: CustomScrollView(
          slivers: [
            MeasurementResults(
              windows: null,
              nodes: rows,
              tests: tests,
              sourceTitles: const {'test': 'sample'},
              active: const {},
            ),
          ],
        ),
      ),
    );
    await tester.pumpWidget(page(const {}));
    expect(find.text('待测 20000'), findsOneWidget);
    expect(find.textContaining('fixture-').evaluate().length, lessThan(60));
    expect(find.text('fixture-19999'), findsNothing);
    await tester.enterText(find.byType(TextField), 'fixture-19999');
    await tester.pump(const Duration(milliseconds: 220));
    expect(find.text('测速结果 · 1'), findsOneWidget);
    await tester.pumpWidget(page(const {'id19999': LiveProbe('passed', 24)}));
    expect(find.text('待测 19999'), findsOneWidget);
    expect(find.text('可用 1'), findsOneWidget);
    expect(find.text('测速结果 · 1'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });
}
