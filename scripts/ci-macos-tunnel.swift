import Darwin
import Foundation
import Mobile
import NetworkExtension

// Exercise the actual Swift/Go boundary without installing a VPN profile.
// A datagram pair stands in for packetFlow. All DNS answers stay in memory.
@main
enum MacTunnelSmoke {
  enum Failure: Error { case settings, response, timeout, lifecycle }

  static func query() -> NEPacket {
    var bytes: [UInt8] = [
      0x45, 0, 0, 57, 0, 1, 0, 0, 64, 17, 0, 0, 172, 19, 0, 1, 172, 19, 0, 2,
      0xc0, 1, 0, 53, 0, 37, 0, 0,
      0x12, 0x34, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0,
      7, 101, 120, 97, 109, 112, 108, 101, 3, 111, 114, 103, 0, 0, 1, 0, 1,
    ]
    var sum = 0
    for i in stride(from: 0, to: 20, by: 2) {
      sum += Int(bytes[i]) * 256 + Int(bytes[i + 1])
    }
    while sum > 65535 { sum = (sum >> 16) + (sum & 65535) }
    bytes[10] = UInt8(truncatingIfNeeded: ~sum >> 8)
    bytes[11] = UInt8(truncatingIfNeeded: ~sum)
    return NEPacket(data: Data(bytes), protocolFamily: sa_family_t(AF_INET))
  }

  static func main() throws {
    let queue = DispatchQueue(label: "AutoClash.CI")
    let engine = AutoClashPacketEngine(queue: queue)
    guard TunnelWire.confirmedState(Data(#"{"state":"running","tunnel":false}"#.utf8)) == nil,
          TunnelWire.object(Data(repeating: 0, count: TunnelWire.maxMessageBytes + 1)) == nil
    else { throw Failure.response }
    for _ in 0..<2 {
      let returned = DispatchSemaphore(value: 0)
      let failed = DispatchSemaphore(value: 0)
      let consumed = DispatchSemaphore(value: 0)
      try queue.sync {
        let settings = try engine.start(
          command: Data(#"{"action":"start","sources":[],"rules":[]}"#.utf8),
          session: UUID(),
          output: { packets in
            for packet in packets {
              let bytes = [UInt8](packet.data)
              guard packet.protocolFamily == sa_family_t(AF_INET), bytes.count >= 57,
                    bytes[9] == 17, bytes[20] == 0, bytes[21] == 53,
                    bytes[28] == 0x12, bytes[29] == 0x34, bytes[30] & 0x80 != 0,
                    bytes[bytes.count - 4] == 198, bytes[bytes.count - 3] == 18 else { continue }
              returned.signal()
            }
          }, failed: { failed.signal() })
        guard settings.mtu?.intValue == 1500,
              settings.ipv4Settings?.includedRoutes?.count == 1,
              settings.ipv6Settings?.includedRoutes?.count == 1,
              settings.dnsSettings?.servers == ["172.19.0.2"] else { throw Failure.settings }
        for input in [#"{"action":"status"}"#, #"{"action":"rules","rules":[{"kind":"subtree","domain":"example.org"}]}"#] {
          let reply = try engine.command(Data(input.utf8))
          guard TunnelWire.confirmedState(reply) != nil,
                TunnelWire.object(reply)?["state"] as? String == "direct" else { throw Failure.response }
        }
        engine.setSleeping(true)
        engine.setSleeping(false)
        engine.receive([query()]) { consumed.signal() }
      }
      guard consumed.wait(timeout: .now() + 2) == .success,
            returned.wait(timeout: .now() + 5) == .success,
            failed.wait(timeout: .now()) == .timedOut else { throw Failure.timeout }
      queue.sync { engine.stop() }
      guard let raw = MobileStatus(),
            TunnelWire.object(Data(raw.utf8))?["state"] as? String == "stopped" else { throw Failure.lifecycle }
    }
    print("Swift packet adapter: settings, rule change, sleep/wake, fake-IP DNS and two restarts passed")
  }
}
