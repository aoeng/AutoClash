#if AUTOCLASH_PACKET_ENGINE
import Darwin
import Foundation
import Mobile
import Network
import NetworkExtension

/// NEPacketTunnelFlow exposes IP packets. The Darwin sing-tun reader expects a
/// datagram per packet, with the address family encoded as a big-endian UInt32.
final class AutoClashPacketEngine: PacketEngine {
  private enum Failure: Error { case startup, transport, invalidCommand }

  private static let mtu = 1500
  private let queue: DispatchQueue
  private var reader: DispatchSourceRead?
  private var healthTimer: DispatchSourceTimer?
  private var socket: Int32 = -1
  private var output: (([NEPacket]) -> Void)?
  private var failed: (() -> Void)?
  private var request: [String: Any] = [:]
  private var home = ""
  private var path: Network.NWPath?
  private var sleeping = false
  private var needsRestart = false
  private var pendingRestart: DispatchWorkItem?
  private var active = false
  private var generation = 0

  init(queue: DispatchQueue) { self.queue = queue }

  func start(command: Data, session: UUID, output: @escaping ([NEPacket]) -> Void,
             failed: @escaping () -> Void) throws -> NEPacketTunnelNetworkSettings {
    guard let request = TunnelWire.object(command) else { throw Failure.invalidCommand }
    self.request = request
    self.output = output
    self.failed = failed
    let directory = try FileManager.default.url(for: .cachesDirectory, in: .userDomainMask,
                                                 appropriateFor: nil, create: true)
      .appendingPathComponent("AutoClashEngine", isDirectory: true)
    try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
    home = directory.path
    try open()

    let settings = NEPacketTunnelNetworkSettings(tunnelRemoteAddress: "172.19.0.2")
    settings.mtu = NSNumber(value: Self.mtu)
    let ipv4 = NEIPv4Settings(addresses: ["172.19.0.1"], subnetMasks: ["255.255.255.252"])
    ipv4.includedRoutes = [NEIPv4Route.default()]
    settings.ipv4Settings = ipv4
    let ipv6 = NEIPv6Settings(addresses: ["fdfe:dcba:9876::1"], networkPrefixLengths: [126])
    ipv6.includedRoutes = [NEIPv6Route.default()]
    settings.ipv6Settings = ipv6
    let dns = NEDNSSettings(servers: ["172.19.0.2"])
    dns.matchDomains = [""]
    settings.dnsSettings = dns
    return settings
  }

  private func open() throws {
    let data = try JSONSerialization.data(withJSONObject: request)
    var pair = [Int32](repeating: -1, count: 2)
    guard socketpair(AF_UNIX, SOCK_DGRAM, 0, &pair) == 0 else { throw Failure.transport }
    // The Go library owns a dup of pair[1] once MobileStart returns.
    let local = pair[0], borrowed = pair[1]
    defer { Darwin.close(borrowed) }
    guard fcntl(local, F_SETFL, O_NONBLOCK) == 0 else {
      Darwin.close(local)
      throw Failure.transport
    }
    let result: String? = MobileStart(Int64(borrowed), home, String(decoding: data, as: UTF8.self), nil)
    guard let result = result, Self.accepted(result) else {
      MobileStop()
      Darwin.close(local)
      throw Failure.startup
    }
    active = true
    socket = local
    let current = generation
    let source = DispatchSource.makeReadSource(fileDescriptor: local, queue: queue)
    source.setEventHandler { [weak self] in
      guard let self = self, current == self.generation else { return }
      self.drain()
    }
    source.setCancelHandler { Darwin.close(local) }
    reader = source
    source.resume()
    let deadline = DispatchTime.now() + .seconds(30)
    let timer = DispatchSource.makeTimerSource(queue: queue)
    timer.schedule(deadline: .now() + .seconds(2), repeating: .seconds(2))
    timer.setEventHandler { [weak self] in
      guard let self = self, current == self.generation, !self.sleeping else { return }
      let response: String? = MobileStatus()
      guard let response = response, Self.accepted(response) else { self.failed?(); return }
      if DispatchTime.now() >= deadline && TunnelWire.object(Data(response.utf8))?["state"] as? String == "connecting" {
        self.failed?()
      }
    }
    healthTimer = timer
    timer.resume()
  }

  private static func accepted(_ response: String) -> Bool {
    let data = Data(response.utf8)
    return TunnelWire.confirmedState(data) != nil
  }

  private func drain() {
    var packets: [NEPacket] = []
    var buffer = [UInt8](repeating: 0, count: Self.mtu + 5)
    for _ in 0..<64 {
      let size = buffer.withUnsafeMutableBytes { bytes in
        Darwin.recv(socket, bytes.baseAddress, bytes.count, 0)
      }
      if size < 0 {
        if errno == EINTR { continue }
        if errno == EAGAIN || errno == EWOULDBLOCK { break }
        failed?()
        return
      }
      guard size > 4, size <= Self.mtu + 4, buffer[0] == 0, buffer[1] == 0, buffer[2] == 0 else { continue }
      let family = Int32(buffer[3])
      let version = buffer[4] >> 4
      guard (family == AF_INET && version == 4) || (family == AF_INET6 && version == 6) else { continue }
      packets.append(NEPacket(data: Data(buffer[4..<size]), protocolFamily: sa_family_t(family)))
    }
    if !packets.isEmpty { output?(packets) }
  }

  func receive(_ packets: [NEPacket], consumed: @escaping () -> Void) {
    send(packets[...], consumed: consumed)
  }

  private func send(_ packets: ArraySlice<NEPacket>, consumed: @escaping () -> Void) {
    guard active else { consumed(); return }
    for index in packets.indices {
      let packet = packets[index]
      let family = Int32(packet.protocolFamily)
      guard (family == AF_INET || family == AF_INET6), packet.data.count <= Self.mtu else { continue }
      var frame = Data([0, 0, 0, UInt8(family)])
      frame.append(packet.data)
      let sent = frame.withUnsafeBytes { Darwin.send(socket, $0.baseAddress, $0.count, 0) }
      if sent == frame.count { continue }
      if sent < 0 && (errno == EAGAIN || errno == ENOBUFS || errno == EINTR) {
        // Hold at most one NEPacketTunnelFlow batch. Do not fetch another one
        // while sing-tun is under pressure, or block stop and network changes.
        let current = generation
        queue.asyncAfter(deadline: .now() + .milliseconds(2)) { [weak self] in
          guard let self = self, self.generation == current else { consumed(); return }
          self.send(packets[index...], consumed: consumed)
        }
        return
      }
      failed?()
      return
    }
    consumed()
  }

  func command(_ data: Data) throws -> Data {
    guard let object = TunnelWire.object(data), let action = object["action"] as? String else {
      throw Failure.invalidCommand
    }
    let response: String? = action == "status" ? MobileStatus() : MobileCommand(String(decoding: data, as: UTF8.self))
    guard let response = response, Self.accepted(response) else { throw Failure.invalidCommand }
    if action == "rules" {
      for (key, value) in object where key != "action" { request[key] = value }
    }
    return Data(response.utf8)
  }

  func networkChanged(_ path: Network.NWPath) {
    defer { self.path = path }
    guard let previous = self.path, previous != path else { return }
    needsRestart = true
    scheduleRestart()
  }

  func setSleeping(_ value: Bool) {
    sleeping = value
    if value { pendingRestart?.cancel() }
    else if needsRestart { scheduleRestart() }
  }

  private func scheduleRestart() {
    pendingRestart?.cancel()
    guard !sleeping else { return }
    let work = DispatchWorkItem { [weak self] in
      guard let self = self, self.active, !self.sleeping, self.path?.status == .satisfied else { return }
      self.close()
      do {
        try self.open()
        self.needsRestart = false
      } catch {
        self.failed?()
      }
    }
    pendingRestart = work
    queue.asyncAfter(deadline: .now() + .milliseconds(300), execute: work)
  }

  private func close() {
    generation += 1
    healthTimer?.cancel()
    healthTimer = nil
    reader?.cancel()
    reader = nil
    socket = -1
    if active { MobileStop() }
    active = false
  }

  func stop() {
    pendingRestart?.cancel()
    pendingRestart = nil
    close()
    request.removeAll()
    output = nil
    failed = nil
  }
}
#endif
