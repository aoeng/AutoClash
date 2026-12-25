import Foundation

@main
enum EngineSmoke {
  static func main() {
    let engine = EnginePipe(executable: URL(fileURLWithPath: CommandLine.arguments[1]))
    func state(_ input: String) -> String {
      TunnelWire.object(Data(engine.call(input).utf8))?["state"] as? String ?? ""
    }
    precondition(state(#"{"action":"status"}"#) == "stopped")
    precondition(state(#"{"action":"start","mode":"unknown"}"#) == "failed")
    precondition(state(#"{"action":"revoke"}"#) == "failed")
    precondition(state(#"{"action":"stop"}"#) == "stopped")
    print("Standalone command bridge handles invalid modes and cleanup")
  }
}
