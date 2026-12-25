#if AUTOCLASH_DESKTOP
import Foundation

// Owned by a single serial queue. No TCP command socket, credentials in
// arguments, or background process surviving the client's input pipe.
final class EnginePipe {
  private let executable: URL
  private var process: Process?
  private var writer: FileHandle?
  private var reader: FileHandle?

  init(executable: URL) { self.executable = executable }

  private func launch() throws {
    let engine = Process()
    let input = Pipe(), output = Pipe()
    engine.executableURL = executable
    engine.environment = [
      "HOME": NSHomeDirectory(), "TMPDIR": NSTemporaryDirectory(),
      "PATH": "/usr/bin:/bin:/usr/sbin:/sbin", "LANG": "en_US.UTF-8",
    ]
    engine.standardInput = input
    engine.standardOutput = output
    engine.standardError = FileHandle.nullDevice
    try engine.run()
    writer = input.fileHandleForWriting
    reader = output.fileHandleForReading
    process = engine
  }

  private func shutdown() {
    try? writer?.close()
    try? reader?.close()
    if process?.isRunning == true { process?.terminate() }
    writer = nil
    reader = nil
    process = nil
  }

  deinit { shutdown() }

  func call(_ request: String) -> String {
    let failure = TunnelWire.state("failed", "无法连接 Mac 网络引擎")
    let data = Data(request.utf8)
    guard !data.contains(10), !data.contains(13),
          let action = TunnelWire.object(data)?["action"] as? String,
          action == "start" || action == "stop" || TunnelWire.forwarded.contains(action)
    else { return failure }
    if process == nil && action != "start" { return TunnelWire.state("stopped") }
    do {
      if process == nil { try launch() }
      guard let engine = process, let writer = writer, let reader = reader, engine.isRunning
      else { shutdown(); return failure }
      let timeout = DispatchWorkItem {
        if engine.isRunning { engine.terminate() }
      }
      DispatchQueue.global().asyncAfter(deadline: .now() + 10, execute: timeout)
      defer { timeout.cancel() }
      try writer.write(contentsOf: data + Data([10]))
      var response = Data()
      while response.count <= TunnelWire.maxMessageBytes {
        let chunk = reader.availableData
        if chunk.isEmpty { break }
        response.append(chunk)
        if response.last == 10 {
          response.removeLast()
          if TunnelWire.object(response)?["state"] is String {
            return String(decoding: response, as: UTF8.self)
          }
          break
        }
      }
    } catch {
      // Child errors and native payloads are never forwarded to the UI.
    }
    shutdown()
    return failure
  }
}
#endif
