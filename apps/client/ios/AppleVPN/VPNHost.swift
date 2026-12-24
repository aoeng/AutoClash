import Foundation
import NetworkExtension
#if os(iOS)
import Flutter
#else
import FlutterMacOS
#endif

@MainActor
final class VPNHost {
  private let channel: FlutterMethodChannel
  private let providerID = (Bundle.main.bundleIdentifier ?? "") + TunnelWire.providerSuffix
  private var revision = 0
  private var mutation: Task<String, Never>?
  private var expectingConnection = false
  private var stopping = false
  private var lastFailure: String?

  init(messenger: FlutterBinaryMessenger) {
    channel = FlutterMethodChannel(name: "autoclash/vpn", binaryMessenger: messenger)
    channel.setMethodCallHandler { [weak self] call, reply in
      let input: String
      switch call.method {
      case "status": input = #"{"action":"status"}"#
      case "command": input = call.arguments as? String ?? ""
      default:
        reply(FlutterMethodNotImplemented)
        return
      }
      Task { @MainActor in
        guard let self = self else {
          reply(TunnelWire.state("failed", "VPN 控制通道已关闭"))
          return
        }
        reply(await self.handle(Data(input.utf8)))
      }
    }
  }

  private func failure(_ message: String) -> String {
    lastFailure = message
    expectingConnection = false
    return TunnelWire.state("failed", message)
  }

  private func handle(_ data: Data) async -> String {
    guard let action = TunnelWire.object(data)?["action"] as? String else {
      return TunnelWire.state("failed", "VPN 指令格式错误")
    }
    // A stop during the system permission prompt invalidates the pending start.
    // Serialize writes so a late save cannot recreate a revoked configuration.
    if action == "stop" || action == "revoke" || action == "start" {
      if action == "start" && mutation != nil { return TunnelWire.state("connecting") }
      revision += 1
      let token = revision
      let prior = mutation
      let operation = Task { @MainActor in
        _ = await prior?.value
        return await self.perform(action, data, token)
      }
      mutation = operation
      let response = await operation.value
      if revision == token { mutation = nil }
      return response
    }
    guard TunnelWire.forwarded.contains(action) else {
      return TunnelWire.state("failed", "Apple VPN 不支持此指令")
    }
    if mutation != nil { return TunnelWire.state("connecting") }
    return await perform(action, data, revision)
  }

  private func perform(_ action: String, _ data: Data, _ token: Int) async -> String {
    if !TunnelWire.engineIncluded && action != "stop" && action != "revoke" {
      if action == "status" && lastFailure == nil { return TunnelWire.state("stopped") }
      return failure(TunnelWire.missingEngine)
    }
    if action == "start" {
      guard TunnelWire.sharedGroup != nil else { return failure("无法访问 VPN 共享容器，请检查应用签名") }
      lastFailure = nil
    }
    do {
      let managers = try await NETunnelProviderManager.loadAllFromPreferences()
      guard token == revision || action == "revoke" else { return TunnelWire.state("stopped") }
      let mine = managers.filter {
        ($0.protocolConfiguration as? NETunnelProviderProtocol)?.providerBundleIdentifier == providerID
      }
      if action == "stop" || action == "revoke" {
        lastFailure = nil
        expectingConnection = false
        for manager in mine {
          manager.connection.stopVPNTunnel()
          if action == "revoke" { try await manager.removeFromPreferences() }
        }
        stopping = action == "stop" && mine.contains(where: { Self.isActive($0.connection.status) })
        if stopping {
          return TunnelWire.state("connecting", "正在关闭 VPN")
        }
        return TunnelWire.state("stopped")
      }
      let active = mine.first { Self.isActive($0.connection.status) }
      if stopping && active != nil { return TunnelWire.state("connecting", "正在关闭 VPN") }
      stopping = false
      if action == "start" && active == nil {
        return try await start(mine.first ?? NETunnelProviderManager(), data, token)
      }
      guard let manager = active else {
        if expectingConnection { return failure("VPN 已中断，请检查系统授权与网络连接") }
        if let message = lastFailure { return TunnelWire.state("failed", message) }
        if action != "status" { return TunnelWire.state("failed", "请先开启 VPN") }
        return TunnelWire.state("stopped")
      }
      guard manager.connection.status == .connected else {
        return TunnelWire.state("connecting", manager.connection.status == .disconnecting ? "正在关闭 VPN" : nil)
      }
      guard let connection = manager.connection as? NETunnelProviderSession else {
        return failure("无法连接 VPN 扩展")
      }
      let request = action == "start" ? Data(#"{"action":"status"}"#.utf8) : data
      let response = await send(request, to: connection)
      guard token == revision, connection.status == .connected else { return TunnelWire.state("stopped") }
      guard let state = TunnelWire.confirmedState(response) else {
        connection.stopVPNTunnel()
        return failure("VPN 扩展未确认可用状态，已请求停用")
      }
      expectingConnection = true
      lastFailure = nil
      return state
    } catch {
      guard token == revision else { return TunnelWire.state("stopped") }
      return failure("VPN 配置或授权失败，请检查系统 VPN 设置和应用签名")
    }
  }

  private func start(_ manager: NETunnelProviderManager, _ data: Data, _ token: Int) async throws -> String {
    let proto = NETunnelProviderProtocol()
    proto.providerBundleIdentifier = providerID
    proto.serverAddress = "AutoClash"
    manager.protocolConfiguration = proto
    manager.localizedDescription = "AutoClash"
    manager.isEnabled = true
    manager.isOnDemandEnabled = false
    try await manager.saveToPreferences()
    try await manager.loadFromPreferences()
    guard revision == token else { return TunnelWire.state("stopped") }
    guard manager.isEnabled, let session = manager.connection as? NETunnelProviderSession else {
      return failure("VPN 配置未生效，请检查系统授权")
    }
    try session.startTunnel(options: [
      TunnelWire.commandKey: data as NSData,
      TunnelWire.sessionKey: UUID().uuidString as NSString,
    ])
    expectingConnection = true
    return TunnelWire.state("connecting")
  }

  private static func isActive(_ status: NEVPNStatus) -> Bool {
    status != .invalid && status != .disconnected
  }

  private func send(_ data: Data, to session: NETunnelProviderSession) async -> Data? {
    await withCheckedContinuation { continuation in
      var completed = false
      let finish: (Data?) -> Void = { response in
        DispatchQueue.main.async {
          if completed { return }
          completed = true
          continuation.resume(returning: response)
        }
      }
      do {
        try session.sendProviderMessage(data, responseHandler: finish)
        DispatchQueue.main.asyncAfter(deadline: .now() + 5) { finish(nil) }
      } catch {
        finish(nil)
      }
    }
  }
}
