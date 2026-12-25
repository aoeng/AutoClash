import Cocoa
import FlutterMacOS
import Security

// Use the signed app's keychain domain. A failed read must not turn into a
// write of the default settings, and subscription URLs never go in defaults.
private enum MacSettings {
  private static var query: [String: Any] {
    [
      kSecClass as String: kSecClassGenericPassword,
      kSecAttrService as String: (Bundle.main.bundleIdentifier ?? "AutoClash") + ".preferences",
      kSecAttrAccount as String: "client.v1",
      kSecUseDataProtectionKeychain as String: true,
    ]
  }

  static func read() -> String? {
    var search = query
    search[kSecReturnData as String] = true
    search[kSecMatchLimit as String] = kSecMatchLimitOne
    var value: CFTypeRef?
    let status = SecItemCopyMatching(search as CFDictionary, &value)
    if status == errSecItemNotFound { return "{}" }
    guard status == errSecSuccess, let data = value as? Data,
          TunnelWire.object(data) != nil else { return nil }
    return String(data: data, encoding: .utf8)
  }

  static func write(_ value: String) -> Bool {
    let data = Data(value.utf8)
    guard TunnelWire.object(data) != nil else { return false }
    let changes = [kSecValueData as String: data]
    let updated = SecItemUpdate(query as CFDictionary, changes as CFDictionary)
    if updated != errSecItemNotFound { return updated == errSecSuccess }
    var item = query
    item[kSecValueData as String] = data
    item[kSecAttrAccessible as String] = kSecAttrAccessibleWhenUnlockedThisDeviceOnly
    return SecItemAdd(item as CFDictionary, nil) == errSecSuccess
  }
}

@MainActor
final class MacDesktop: NSObject {
  private weak var window: NSWindow?
  private let channel: FlutterMethodChannel
  private let storage = DispatchQueue(label: "AutoClash.Settings")
  private let item = NSStatusBar.system.statusItem(withLength: NSStatusItem.squareLength)
  private let connection = NSMenuItem(title: "连接", action: #selector(toggle), keyEquivalent: "")
  private let label = NSMenuItem(title: "AutoClash", action: nil, keyEquivalent: "")
  private var connected = false

  init(window: NSWindow, messenger: FlutterBinaryMessenger) {
    self.window = window
    channel = FlutterMethodChannel(name: "autoclash/mac", binaryMessenger: messenger)
    super.init()
    let menu = NSMenu()
    menu.autoenablesItems = false
    label.isEnabled = false
    menu.addItem(label)
    menu.addItem(.separator())
    connection.target = self
    connection.isEnabled = false
    menu.addItem(connection)
    menu.addItem(withTitle: "显示窗口", action: #selector(showWindow), keyEquivalent: "").target = self
    menu.addItem(withTitle: "节点", action: #selector(showNodes), keyEquivalent: "").target = self
    menu.addItem(.separator())
    menu.addItem(withTitle: "退出客户端", action: #selector(quit), keyEquivalent: "").target = self
    item.menu = menu
    update("connecting")
    channel.setMethodCallHandler { [weak self] call, reply in
      guard let self = self else { reply(nil); return }
      switch call.method {
      case "readPreferences":
        self.storage.async {
          let value = MacSettings.read()
          DispatchQueue.main.async { reply(value) }
        }
      case "writePreferences":
        guard let raw = call.arguments as? String else { reply(false); return }
        self.storage.async {
          let saved = MacSettings.write(raw)
          DispatchQueue.main.async { reply(saved) }
        }
      case "state":
        if let phase = call.arguments as? String { self.update(phase) }
        reply(nil)
      default:
        reply(FlutterMethodNotImplemented)
      }
    }
  }

  private func update(_ phase: String) {
    let active = phase == "running" || phase == "noNodes"
    connected = active
    let text: String
    switch phase {
    case "running": text = "已连接"
    case "noNodes": text = "已连接 · 全部直连"
    case "connecting": text = "正在处理"
    case "failed": text = "连接失败"
    default: text = "已断开"
    }
    label.title = "AutoClash · " + text
    connection.title = active ? "断开" : "连接"
    connection.isEnabled = phase != "connecting"
    item.button?.toolTip = label.title
    item.button?.image = NSImage(systemSymbolName: active ? "shield.fill" : "shield",
                                 accessibilityDescription: label.title)
  }

  @objc private func showWindow() {
    NSApp.activate(ignoringOtherApps: true)
    window?.makeKeyAndOrderFront(nil)
  }

  @objc private func toggle() {
    connection.isEnabled = false
    if !connected { showWindow() }
    channel.invokeMethod("toggle", arguments: nil)
  }

  @objc private func showNodes() {
    showWindow()
    channel.invokeMethod("nodes", arguments: nil)
  }

  @objc private func quit() {
    channel.invokeMethod("flush", arguments: nil) { _ in NSApp.terminate(nil) }
  }
}
