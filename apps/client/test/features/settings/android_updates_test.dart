import 'dart:async';

import 'package:autoclash/app/app_theme.dart';
import 'package:autoclash/features/settings/application/android_update_host.dart';
import 'package:autoclash/features/settings/application/android_updates.dart';
import 'package:autoclash/features/settings/domain/android_release.dart';
import 'package:autoclash/features/settings/presentation/settings_page.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

Map<String, dynamic> release(
  int build, {
  bool preview = false,
  bool draft = false,
  String prefix = 'android-v',
  Iterable<String> abis = androidAbis,
}) => {
  'tag_name': '${prefix}0.4.3+$build',
  'draft': draft,
  'prerelease': preview,
  'assets': [
    for (final abi in abis)
      <String, dynamic>{
        'name': 'AutoClash-0.4.3-$build-android-$abi.apk',
        'state': 'uploaded',
        'size': 30000000,
        'digest': 'sha256:${'a' * 64}',
      },
    {'name': 'AutoClash-linux-x64.tar.gz'},
  ],
};

class FakeHost extends AndroidUpdateHost {
  bool automatic = false;
  bool previews = false;
  List<String> abis = ['arm64-v8a', 'armeabi-v7a'];
  List<dynamic> feed = [release(12)];
  final downloads = <String>[];
  int checks = 0;
  int installs = 0;
  InstallResult result = InstallResult.opened;
  Completer<void>? gate;
  bool invalid = false;

  @override
  Future<AndroidDevice> info() async => (
    version: '0.4.2',
    build: 10,
    abis: abis,
    automatic: automatic,
    previews: previews,
  );

  @override
  Future<void> save(bool automatic, bool previews) async {
    this.automatic = automatic;
    this.previews = previews;
  }

  @override
  Future<List<dynamic>> releases() async {
    checks++;
    await gate?.future;
    return feed;
  }

  @override
  Future<void> download(AndroidRelease apk, void Function(int) progress) async {
    downloads.add(apk.filename);
    progress(100);
    if (invalid) throw const FormatException();
  }

  @override
  Future<InstallResult> install(AndroidRelease apk) async {
    installs++;
    return result;
  }
}

void main() {
  late FakeHost host;
  late AndroidUpdates updates;
  setUp(() {
    host = FakeHost();
    updates = AndroidUpdates(host, (_) {});
    addTearDown(updates.dispose);
  });

  test('picks the first supported system ABI and the highest allowed build', () {
    final feed = [
      release(22, prefix: 'v', abis: []),
      release(21, draft: true),
      release(19, preview: true),
      release(12, prefix: 'android-linux-v'),
      release(13),
      release(11),
    ];
    for (final abi in androidAbis) {
      final preferred = preferredAbi(['unknown', abi, ...androidAbis]);
      expect(preferred, abi);
      final apk = AndroidRelease.select(
        feed,
        installed: 10,
        abi: preferred!,
        previews: false,
      )!;
      expect(apk.build, 13);
      expect(
        apk.url.toString(),
        'https://github.com/aoeng/AutoClash/releases/download/'
        'android-v0.4.3%2B13/AutoClash-0.4.3-13-android-$abi.apk',
      );
    }
    expect(
      AndroidRelease.select(feed, installed: 13, abi: 'x86_64', previews: false),
      isNull,
    );
  });

  test('never downloads an unsupported ABI or a wrong architecture', () async {
    host.abis = ['x86'];
    host.automatic = true;
    await updates.init();
    expect(host.checks, 0);
    expect(updates.phase, AndroidUpdatePhase.unsupported);
    host.abis = ['arm64-v8a', 'armeabi-v7a'];
    host.feed = [release(13, abis: ['armeabi-v7a'])];
    await updates.init();
    expect(updates.phase, AndroidUpdatePhase.unsupported);
    expect(host.downloads, isEmpty);
  });

  test('rejects incorrect or ambiguous asset metadata', () async {
    await updates.init();
    for (final change in <Map<String, dynamic>>[
      {'state': 'new'},
      {'size': 0},
      {'size': 134217729},
      {'digest': 'sha256:short'},
      {'digest': null},
    ]) {
      final entry = release(11);
      (entry['assets'] as List).first.addAll(change);
      host.feed = [entry];
      await updates.check();
      expect(updates.phase, AndroidUpdatePhase.invalid);
    }
    host.feed = [release(11)];
    final assets = host.feed.single['assets'] as List;
    assets.add(assets.first);
    await updates.check();
    expect(updates.phase, AndroidUpdatePhase.invalid);
    expect(host.downloads, isEmpty);
  });

  test('only accepts HTTPS redirects to exact GitHub asset hosts', () {
    expect(
      allowedApkRedirect(Uri.parse('https://release-assets.githubusercontent.com/a')),
      isTrue,
    );
    for (final url in [
      'http://objects.githubusercontent.com/a',
      'https://example.com/a',
      'https://release-assets.githubusercontent.com.example.com/a',
      'https://objects.githubusercontent.com:8443/a',
      'https://user@objects.githubusercontent.com/a',
    ]) {
      expect(allowedApkRedirect(Uri.parse(url)), isFalse);
    }
  });

  test('auto-download is opt-in and never invokes the installer', () async {
    host.feed = [release(15, preview: true)];
    await updates.init();
    expect(host.checks, 0);
    await updates.configure(enable: true);
    expect(host.downloads, isEmpty);
    await updates.configure(includePreviews: true);
    expect(host.previews && host.automatic, isTrue);
    expect(host.downloads, ['AutoClash-0.4.3-15-android-arm64-v8a.apk']);
    expect(updates.ready, isTrue);
    expect(host.installs, 0);
    await updates.configure(includePreviews: false);
    await updates.install();
    expect(host.installs, 0);
    expect(updates.next, isNull);
  });

  test('prevents overlapping checks and rejects invalid downloads', () async {
    host.automatic = true;
    host.gate = Completer();
    host.invalid = true;
    final starting = updates.init();
    await Future<void>.delayed(Duration.zero);
    await updates.check();
    host.gate!.complete();
    await starting;
    expect(host.checks, 1);
    expect(updates.phase, AndroidUpdatePhase.invalid);
    await updates.install();
    expect(host.installs, 0);
  });

  testWidgets('manual update handles installation settings and revalidation', (
    tester,
  ) async {
    await updates.init();
    await tester.pumpWidget(
      AndroidUpdateScope(
        controller: updates,
        child: MaterialApp(
          theme: buildLightTheme(),
          home: SettingsPage(
            themeMode: ThemeMode.light,
            onThemeModeChanged: (_) {},
          ),
        ),
      ),
    );
    expect(find.text('arm64-v8a'), findsOneWidget);
    await tester.tap(find.text('检查更新'));
    await tester.pumpAndSettle();
    expect(host.downloads, isEmpty);
    await tester.tap(find.text('下载 30.0 MB'));
    await tester.pumpAndSettle();
    host.result = InstallResult.permission;
    await tester.tap(find.text('安装更新'));
    await tester.pumpAndSettle();
    expect(updates.phase, AndroidUpdatePhase.permission);
    host.result = InstallResult.invalid;
    await tester.tap(find.text('安装更新'));
    await tester.pumpAndSettle();
    expect(updates.phase, AndroidUpdatePhase.invalid);
    expect(find.text('安装更新'), findsNothing);
  });
}
