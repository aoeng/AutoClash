import 'package:autoclash/app/app_theme.dart';
import 'package:autoclash/features/home/application/vpn_controller.dart';
import 'package:autoclash/features/home/domain/vpn_snapshot.dart';
import 'package:autoclash/features/home/presentation/home_page.dart';
import 'package:flutter/gestures.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

void main() {
  Future<void> pumpHome(WidgetTester tester, PreviewVpnController controller) {
    tester.view.devicePixelRatio = 1;
    tester.view.physicalSize = const Size(900, 1100);
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);

    return tester.pumpWidget(
      MaterialApp(
        theme: buildLightTheme(),
        home: HomePage(
          controller: controller,
          themeMode: ThemeMode.light,
          onThemeModeChanged: (_) {},
        ),
      ),
    );
  }

  testWidgets('renders preview mode with demo node and disabled switch', (
    tester,
  ) async {
    await pumpHome(tester, PreviewVpnController());

    expect(find.text('客户端预览'), findsOneWidget);
    expect(find.textContaining('示例数据'), findsOneWidget);
    expect(find.text('东京 · 樱花-03'), findsOneWidget);
    expect(find.textContaining('42 ms'), findsOneWidget);
    expect(find.text('代理'), findsNWidgets(3));
  });

  testWidgets(
    'Windows scrolls at the window edge only when content overflows',
    (tester) async {
      await pumpHome(tester, PreviewVpnController());
      final scrollbar = find.byType(Scrollbar);
      expect(tester.getRect(scrollbar).right, 900);

      final position = tester
          .state<ScrollableState>(find.byType(Scrollable))
          .position;
      Future<void> scrollDown() => tester.sendEventToBinding(
        const PointerScrollEvent(
          position: Offset(450, 230),
          scrollDelta: Offset(0, 120),
        ),
      );

      expect(position.maxScrollExtent, 0);
      await scrollDown();
      await tester.pumpAndSettle();
      expect(position.pixels, 0);

      tester.view.physicalSize = const Size(900, 350);
      await tester.pumpAndSettle();
      expect(position.maxScrollExtent, greaterThan(0));
      await scrollDown();
      await tester.pumpAndSettle();
      expect(position.pixels, greaterThan(0));
      expect(tester.getRect(scrollbar).right, 900);
    },
    variant: const TargetPlatformVariant({TargetPlatform.windows}),
  );

  testWidgets('adds a domain to the proxy list when requested', (tester) async {
    final controller = PreviewVpnController();
    await pumpHome(tester, controller);

    await tester.tap(find.text('代理').first);
    await tester.pump();

    expect(find.text('已加入'), findsOneWidget);
    expect(find.textContaining('加入代理名单'), findsOneWidget);
  });

  testWidgets('manual node selection is reflected for the current session', (
    tester,
  ) async {
    final controller = PreviewVpnController();
    await pumpHome(tester, controller);
    controller.previewPhase(VpnPhase.running);
    await tester.pump();

    expect(find.text('当前节点 · 自动选择'), findsOneWidget);

    await tester.tap(find.text('查看所有节点'));
    await tester.pumpAndSettle();
    expect(find.text('选择节点'), findsOneWidget);

    await tester.tap(find.text('新加坡 · 狮城-12'));
    await tester.pumpAndSettle();

    expect(find.text('当前节点 · 手动选择'), findsOneWidget);
    expect(find.text('新加坡 · 狮城-12'), findsOneWidget);
  });
}
