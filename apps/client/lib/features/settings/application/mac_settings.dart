import 'package:flutter/services.dart';
import 'package:flutter/widgets.dart';

enum MacMode { proxy, tun }

class MacSettingsScope extends InheritedNotifier<MacSettings> {
  const MacSettingsScope({
    required MacSettings controller,
    required super.child,
    super.key,
  }) : super(notifier: controller);

  static MacSettings? of(BuildContext context) =>
      context.dependOnInheritedWidgetOfExactType<MacSettingsScope>()?.notifier;
}

/// Login registration belongs to macOS. Silent launch and VPN startup are
/// independent, opt-in settings stored with the user's local preferences.
class MacSettings extends ChangeNotifier {
  MacSettings({
    this.mode,
    required this.available,
    required this.silentStart,
    required this.autoConnect,
    required this.onChanged,
    required this.revoke,
    required this.notice,
  });

  static const channel = MethodChannel('autoclash/mac');
  final bool available;
  MacMode? mode;
  bool canSwitch = true;

  void setMode(MacMode value) {
    if (mode == null || mode == value || !canSwitch) return;
    mode = value;
    onChanged();
    notifyListeners();
  }

  void allowSwitch(bool value) {
    if (canSwitch == value || _disposed) return;
    canSwitch = value;
    notifyListeners();
  }

  bool silentStart;
  bool autoConnect;
  final VoidCallback onChanged;
  final Future<bool> Function() revoke;
  final ValueChanged<String> notice;
  bool? login;
  bool busy = false;
  bool _disposed = false;

  void setSilentStart(bool value) {
    silentStart = value;
    onChanged();
    notifyListeners();
  }

  void setAutoConnect(bool value) {
    autoConnect = value;
    onChanged();
    notifyListeners();
  }

  Future<void> syncLogin([bool? value]) async {
    if (busy || _disposed) return;
    busy = true;
    notifyListeners();
    try {
      final state = await channel.invokeMethod<String>('loginItem', value);
      if (_disposed) return;
      login = switch (state) {
        'on' => true,
        'off' || 'approval' => false,
        _ => null,
      };
      if (value != null && value != login) {
        notice(state == 'approval' ? '请在系统设置的登录项中允许 AutoClash' : '登录项未更改');
      }
    } on Object {
      if (!_disposed && value != null) notice('无法更改登录项');
    } finally {
      busy = false;
      if (!_disposed) notifyListeners();
    }
  }

  @override
  void dispose() {
    _disposed = true;
    super.dispose();
  }
}
