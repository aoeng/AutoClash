import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../domain/android_release.dart';
import 'android_update_host.dart';

class AndroidUpdateScope extends InheritedNotifier<AndroidUpdates> {
  const AndroidUpdateScope({
    required AndroidUpdates controller,
    required super.child,
    super.key,
  }) : super(notifier: controller);

  static AndroidUpdates? of(BuildContext context) =>
      context.dependOnInheritedWidgetOfExactType<AndroidUpdateScope>()?.notifier;
}

enum AndroidUpdatePhase {
  loading,
  idle,
  checking,
  current,
  available,
  downloading,
  ready,
  permission,
  unsupported,
  invalid,
  failed,
  installing,
  retryInstall,
}

class AndroidUpdates extends ChangeNotifier {
  AndroidUpdates(this.host, this.notice);

  final AndroidUpdateHost host;
  final ValueChanged<String> notice;
  AndroidDevice? device;
  AndroidRelease? next;
  AndroidUpdatePhase phase = AndroidUpdatePhase.loading;
  bool automatic = false;
  bool previews = false;
  int progress = 0;
  bool _saving = false;
  bool _disposed = false;
  Timer? _daily;

  String? get abi => preferredAbi(device?.abis ?? const []);
  bool get busy =>
      _saving ||
      const {
        AndroidUpdatePhase.loading,
        AndroidUpdatePhase.checking,
        AndroidUpdatePhase.downloading,
        AndroidUpdatePhase.installing,
      }.contains(phase);
  bool get ready => const {
    AndroidUpdatePhase.ready,
    AndroidUpdatePhase.permission,
    AndroidUpdatePhase.retryInstall,
  }.contains(phase);

  String get label => switch (phase) {
    AndroidUpdatePhase.loading => '正在读取版本',
    AndroidUpdatePhase.idle => '',
    AndroidUpdatePhase.checking => '正在检查更新',
    AndroidUpdatePhase.current => '暂无可用更新',
    AndroidUpdatePhase.available => '发现新版本 ${next!.label}',
    AndroidUpdatePhase.downloading =>
      progress == 100 ? '正在校验' : '正在下载 $progress%',
    AndroidUpdatePhase.ready => '${next!.label} 已验证',
    AndroidUpdatePhase.permission => '允许安装此来源的应用后，请再次点安装',
    AndroidUpdatePhase.unsupported => '暂无匹配此设备的安装包',
    AndroidUpdatePhase.invalid => '更新校验失败',
    AndroidUpdatePhase.failed => '更新失败，请重试',
    AndroidUpdatePhase.installing => '正在验证安装包',
    AndroidUpdatePhase.retryInstall => '未能打开系统安装器，请重试',
  };

  void _set(AndroidUpdatePhase value) {
    if (_disposed) return;
    phase = value;
    notifyListeners();
  }

  Future<void> init() async {
    _set(AndroidUpdatePhase.loading);
    try {
      final info = await host.info();
      if (_disposed) return;
      device = info;
      automatic = info.automatic;
      previews = info.previews;
      _set(
        abi == null ? AndroidUpdatePhase.unsupported : AndroidUpdatePhase.idle,
      );
      _schedule();
      if (automatic) await check();
    } on Object {
      _set(AndroidUpdatePhase.failed);
    }
  }

  void _schedule() {
    _daily?.cancel();
    if (automatic && abi != null) {
      _daily = Timer.periodic(const Duration(days: 1), (_) {
        if (!ready) unawaited(check());
      });
    }
  }

  Future<void> configure({bool? enable, bool? includePreviews}) async {
    if (busy || _disposed || abi == null) return;
    _saving = true;
    notifyListeners();
    try {
      await host.save(enable ?? automatic, includePreviews ?? previews);
      if (_disposed) return;
      automatic = enable ?? automatic;
      if (includePreviews != null) {
        previews = includePreviews;
        next = null;
        phase = AndroidUpdatePhase.idle;
      }
      _schedule();
    } on Object {
      if (!_disposed) notice('无法保存更新设置');
      return;
    } finally {
      _saving = false;
      if (!_disposed) notifyListeners();
    }
    if (automatic && !ready) await check();
  }

  Future<void> check() async {
    if (_disposed || busy) return;
    if (device == null) return init();
    if (abi == null) return;
    next = null;
    _set(AndroidUpdatePhase.checking);
    try {
      final list = await host.releases();
      if (_disposed) return;
      next = AndroidRelease.select(
        list,
        installed: device!.build,
        abi: abi!,
        previews: previews,
      );
      if (next == null) {
        _set(AndroidUpdatePhase.current);
      } else {
        _set(AndroidUpdatePhase.available);
        if (automatic) await download();
      }
    } on UnsupportedError {
      _set(AndroidUpdatePhase.unsupported);
    } on FormatException {
      _set(AndroidUpdatePhase.invalid);
    } on Object {
      _set(AndroidUpdatePhase.failed);
    }
  }

  Future<void> download() async {
    if (_disposed || busy || phase != AndroidUpdatePhase.available) return;
    progress = 0;
    _set(AndroidUpdatePhase.downloading);
    try {
      await host.download(next!, (value) {
        if (!_disposed && value != progress) {
          progress = value;
          notifyListeners();
        }
      });
      _set(AndroidUpdatePhase.ready);
      if (!_disposed && automatic) {
        notice('新版本 ${next!.label} 已下载，可在设置中安装');
      }
    } on FormatException {
      _set(AndroidUpdatePhase.invalid);
    } on Object {
      _set(AndroidUpdatePhase.failed);
    }
  }

  Future<void> install() async {
    if (_disposed || busy || !ready) return;
    _set(AndroidUpdatePhase.installing);
    try {
      _set(switch (await host.install(next!)) {
        InstallResult.opened => AndroidUpdatePhase.ready,
        InstallResult.permission => AndroidUpdatePhase.permission,
        InstallResult.invalid => AndroidUpdatePhase.invalid,
        InstallResult.retry => AndroidUpdatePhase.retryInstall,
      });
    } on Object {
      _set(AndroidUpdatePhase.retryInstall);
    }
  }

  @override
  void dispose() {
    _disposed = true;
    _daily?.cancel();
    super.dispose();
  }
}
