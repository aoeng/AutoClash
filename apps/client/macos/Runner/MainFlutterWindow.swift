import Cocoa
import FlutterMacOS

class MainFlutterWindow: NSWindow {
  #if AUTOCLASH_DESKTOP
  private var engineChannel: FlutterMethodChannel?
  #else
  private var vpnHost: VPNHost?
  #endif
  private var desktop: MacDesktop?

  override func awakeFromNib() {
    let flutterViewController = FlutterViewController()
    let windowFrame = self.frame
    self.contentViewController = flutterViewController
    self.setFrame(windowFrame, display: true)

    RegisterGeneratedPlugins(registry: flutterViewController)
    #if AUTOCLASH_DESKTOP
    signal(SIGPIPE, SIG_IGN)
    let queue = DispatchQueue(label: "AutoClash.Network")
    let engine = EnginePipe(executable: Bundle.main.bundleURL.appendingPathComponent("Contents/Helpers/AutoClashEngine"))
    let channel = FlutterMethodChannel(name: "autoclash/vpn", binaryMessenger: flutterViewController.engine.binaryMessenger)
    channel.setMethodCallHandler { call, reply in
      let request: String
      switch call.method {
      case "status": request = #"{"action":"status"}"#
      case "command": request = call.arguments as? String ?? ""
      default: reply(FlutterMethodNotImplemented); return
      }
      queue.async {
        let result = engine.call(request)
        DispatchQueue.main.async { reply(result) }
      }
    }
    engineChannel = channel
    #else
    vpnHost = VPNHost(messenger: flutterViewController.engine.binaryMessenger)
    #endif
    desktop = MacDesktop(window: self, messenger: flutterViewController.engine.binaryMessenger)

    super.awakeFromNib()
  }

  override func performClose(_ sender: Any?) {
    if desktop != nil { orderOut(sender) } else { super.performClose(sender) }
  }
}
