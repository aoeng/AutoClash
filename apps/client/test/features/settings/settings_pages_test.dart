import 'package:autoclash/app/app_theme.dart';
import 'package:autoclash/features/rules/application/rules_controller.dart';
import 'package:autoclash/features/rules/presentation/proxy_domains_page.dart';
import 'package:autoclash/features/subscriptions/application/subscriptions_controller.dart';
import 'package:autoclash/features/subscriptions/presentation/subscriptions_page.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

void main() {
  Future<void> pumpAtWindow(WidgetTester tester, Widget home) async {
    tester.view.devicePixelRatio = 1;
    tester.view.physicalSize = const Size(900, 1000);
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);
    await tester.pumpWidget(MaterialApp(theme: buildLightTheme(), home: home));
  }

  testWidgets('proxy domains page lists built-in rules and toggles', (
    tester,
  ) async {
    final controller = PreviewRulesController();
    addTearDown(controller.dispose);
    await pumpAtWindow(tester, ProxyDomainsPage(controller: controller));

    expect(find.text('google.com'), findsOneWidget);
    expect(find.text('内置规则'), findsOneWidget);

    expect(find.text('GFWList'), findsOneWidget);
    final list = controller.rules.singleWhere((rule) => rule.isGfwList);
    final domain = controller.rules.singleWhere(
      (rule) => rule.domain == 'google.com',
    );
    final toggle = find.byKey(ObjectKey(domain));
    expect(tester.widget<Switch>(toggle).value, isTrue);
    await tester.tap(find.byKey(ObjectKey(list)));
    await tester.pump();
    expect(
      controller.rules.singleWhere((rule) => rule.isGfwList).enabled,
      isFalse,
    );
    expect(tester.widget<Switch>(toggle).value, isTrue);

    await tester.tap(toggle);
    await tester.pump();

    final google = controller.rules.firstWhere(
      (rule) => rule.domain == 'google.com',
    );
    expect(google.enabled, isFalse);
  });

  testWidgets('subscriptions page lists disabled sources and toggles', (
    tester,
  ) async {
    final controller = PreviewSubscriptionsController();
    addTearDown(controller.dispose);
    await pumpAtWindow(tester, SubscriptionsPage(controller: controller));

    expect(find.text('Pawdroid 免费节点'), findsOneWidget);
    expect(controller.publicCdn, isTrue);
    await tester.tap(find.text('公开源优先 CDN'));
    await tester.pump();
    expect(controller.publicCdn, isFalse);
    expect(controller.sources.any((s) => s.enabled), isFalse);
    expect(tester.widget<Switch>(find.byType(Switch).first).value, isFalse);

    await tester.tap(find.byType(Switch).first);
    await tester.pump();

    expect(controller.sources.first.enabled, isTrue);
  });

  testWidgets('enables public sources in one update and saves their IDs', (
    tester,
  ) async {
    final saves = <List<String>>[];
    final controller = PreviewSubscriptionsController(
      onPublicSourcesChanged: saves.add,
    )..addManualSource('https://example.com/subscription');
    final manual = controller.sources.last;
    controller.setEnabled(manual.id, false);
    addTearDown(controller.dispose);
    var changes = 0;
    controller.addListener(() => changes++);
    await pumpAtWindow(tester, SubscriptionsPage(controller: controller));

    await tester.tap(find.text('全部启用'));
    await tester.pump();

    final public = controller.sources.where((source) => !source.isManual);
    expect(public.every((source) => source.enabled), isTrue);
    expect(controller.sources.last.enabled, isFalse);
    expect(saves.single, public.map((source) => source.id).toList());
    expect(changes, 1);
  });
}
