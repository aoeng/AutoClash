import Foundation

// Compiled into both Runner and its PacketTunnel extension on iOS and macOS.
enum TunnelWire {
  static let providerSuffix = ".PacketTunnel"
  static let commandKey = "AutoClashCommand"
  static let sessionKey = "AutoClashSession"
  static let maxMessageBytes = 1024 * 1024
  static let missingEngine = "此版本尚未接入 Apple 数据包转发引擎，无法开启 VPN"
  static let forwarded: Set<String> = [
    "status", "nodes", "select", "auto", "rules", "initialize", "cancel", "clear_failures",
  ]

  static var engineIncluded: Bool {
    guard let directory = Bundle.main.builtInPlugInsURL,
      let provider = Bundle(url: directory.appendingPathComponent("PacketTunnel.appex"))
      else { return false }
    return provider.object(forInfoDictionaryKey: "AutoClashEngine") as? String == "Mobile"
  }

  static var sharedGroup: String? {
    guard let id = Bundle.main.bundleIdentifier else { return nil }
    let appID = id.hasSuffix(providerSuffix) ? String(id.dropLast(providerSuffix.count)) : id
    let group = "group." + appID
    guard FileManager.default.containerURL(forSecurityApplicationGroupIdentifier: group) != nil
    else { return nil }
    return group
  }

  static func object(_ data: Data) -> [String: Any]? {
    guard data.count <= maxMessageBytes else { return nil }
    return try? JSONSerialization.jsonObject(with: data) as? [String: Any]
  }

  static func state(_ name: String, _ message: String? = nil) -> String {
    var response: [String: Any] = ["state": name, "tunnel": false]
    if let message = message { response["message"] = message }
    guard let data = try? JSONSerialization.data(withJSONObject: response) else {
      return #"{"state":"failed","tunnel":false}"#
    }
    return String(decoding: data, as: UTF8.self)
  }

  // Only report a working tunnel when both the system and the engine confirm it.
  static func confirmedState(_ data: Data?) -> String? {
    guard let data = data, let result = object(data),
      let phase = result["state"] as? String else { return nil }
    if phase == "connecting" { return state("connecting") }
    guard (phase == "running" || phase == "direct"), result["tunnel"] as? Bool == true else { return nil }
    return String(data: data, encoding: .utf8)
  }
}
