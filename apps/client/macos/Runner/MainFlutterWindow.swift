import Cocoa
import FlutterMacOS

class MainFlutterWindow: NSWindow {
  private var vpnHost: VPNHost?
  private var desktop: MacDesktop?

  override func awakeFromNib() {
    let flutterViewController = FlutterViewController()
    let windowFrame = self.frame
    self.contentViewController = flutterViewController
    self.setFrame(windowFrame, display: true)

    RegisterGeneratedPlugins(registry: flutterViewController)
    vpnHost = VPNHost(messenger: flutterViewController.engine.binaryMessenger)
    desktop = MacDesktop(window: self, messenger: flutterViewController.engine.binaryMessenger)

    super.awakeFromNib()
  }

  override func performClose(_ sender: Any?) {
    if desktop != nil { orderOut(sender) } else { super.performClose(sender) }
  }
}
