import '../../domain/vpn_snapshot.dart';

String connectionTitle(
  VpnPhase phase, {
  bool systemProxy = false,
  bool windowsTun = false,
  bool nativeVpn = false,
  bool stopping = false,
  bool recovering = false,
}) {
  final mode = windowsTun
      ? 'TUN'
      : systemProxy
      ? '系统代理'
      : nativeVpn
      ? 'VPN'
      : '';
  return switch (phase) {
    VpnPhase.preview => '客户端预览',
    VpnPhase.stopped => mode.isEmpty ? '已关闭' : '$mode 已关闭',
    VpnPhase.connecting =>
      stopping
          ? '正在关闭'
          : recovering
          ? '正在恢复连接'
          : systemProxy
          ? '正在筛选节点'
          : '正在连接',
    VpnPhase.running => mode.isEmpty ? '已连接' : '$mode 已开启',
    VpnPhase.noNodes => mode.isEmpty ? '已开启 · 全部直连' : '$mode 已开启 · 全部直连',
    VpnPhase.failed => mode.isEmpty ? '连接失败' : '$mode 连接失败',
  };
}
