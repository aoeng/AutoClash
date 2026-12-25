import Foundation
import Network
import NetworkExtension

/// Adapter supplied by the in-process packet engine. All calls are serialized
/// on the provider queue. Expensive network work must run off that queue.
protocol PacketEngine: AnyObject {
  func start(command: Data, session: UUID, output: @escaping ([NEPacket]) -> Void,
             failed: @escaping () -> Void) throws -> NEPacketTunnelNetworkSettings
  func receive(_ packets: [NEPacket], consumed: @escaping () -> Void)
  func command(_ data: Data) throws -> Data
  func networkChanged(_ path: Network.NWPath)
  func setSleeping(_ value: Bool)
  func stop()
}

final class PacketTunnelProvider: NEPacketTunnelProvider {
  private let queue = DispatchQueue(label: "AutoClash.PacketTunnel")
  private var engine: PacketEngine?
  private var session: UUID?
  private var monitor: NWPathMonitor?
  private var startReply: ((Error?) -> Void)?
  private let unavailable = NSError(domain: "AutoClash.PacketTunnel", code: 1)

  private func makeEngine() -> PacketEngine? {
    #if AUTOCLASH_PACKET_ENGINE
    return AutoClashPacketEngine(queue: queue)
    #else
    return nil
    #endif
  }

  override func startTunnel(options: [String: NSObject]?, completionHandler: @escaping (Error?) -> Void) {
    queue.async {
      guard self.engine == nil, TunnelWire.sharedGroup != nil,
        let command = options?[TunnelWire.commandKey] as? Data,
        let token = options?[TunnelWire.sessionKey] as? String,
        let id = UUID(uuidString: token),
        TunnelWire.object(command)?["action"] as? String == "start",
        let engine = self.makeEngine() else {
        completionHandler(self.unavailable)
        return
      }
      self.engine = engine
      self.session = id
      self.startReply = completionHandler
      self.queue.asyncAfter(deadline: .now() + 20) { [weak self] in
        guard let self = self, self.session == id, self.startReply != nil else { return }
        self.fail(id)
      }
      do {
        let settings = try engine.start(command: command, session: id, output: { [weak self] packets in
          self?.write(packets, id)
        }, failed: { [weak self] in
          self?.queue.async { [weak self] in self?.fail(id) }
        })
        self.setTunnelNetworkSettings(settings) { error in
          self.queue.async {
            guard self.session == id else { return }
            guard error == nil else { self.fail(id); return }
            self.watchNetwork(id)
            self.readPackets(id)
            let reply = self.startReply
            self.startReply = nil
            reply?(nil)
          }
        }
      } catch {
        self.fail(id)
      }
    }
  }

  private func watchNetwork(_ id: UUID) {
    let monitor = NWPathMonitor()
    monitor.pathUpdateHandler = { [weak self] path in
      guard let self = self, self.session == id else { return }
      self.engine?.networkChanged(path)
    }
    self.monitor = monitor
    monitor.start(queue: queue)
  }

  private func readPackets(_ id: UUID) {
    packetFlow.readPacketObjects { [weak self] packets in
      guard let self = self else { return }
      self.queue.async {
        guard self.session == id, let engine = self.engine else { return }
        engine.receive(packets) { [weak self] in
          guard let self = self, self.session == id else { return }
          self.readPackets(id)
        }
      }
    }
  }

  private func write(_ packets: [NEPacket], _ id: UUID) {
    queue.async {
      guard self.session == id, self.startReply == nil, !packets.isEmpty else { return }
      if !self.packetFlow.writePacketObjects(packets) { self.fail(id) }
    }
  }

  override func handleAppMessage(_ messageData: Data, completionHandler: ((Data?) -> Void)?) {
    queue.async {
      guard self.startReply == nil, let engine = self.engine,
        let action = TunnelWire.object(messageData)?["action"] as? String,
        TunnelWire.forwarded.contains(action),
        let response = try? engine.command(messageData),
        TunnelWire.confirmedState(response) != nil else {
        completionHandler?(nil)
        return
      }
      completionHandler?(response)
    }
  }

  override func sleep(completionHandler: @escaping () -> Void) {
    queue.async {
      self.engine?.setSleeping(true)
      completionHandler()
    }
  }

  override func wake() {
    queue.async { self.engine?.setSleeping(false) }
  }

  override func stopTunnel(with reason: NEProviderStopReason, completionHandler: @escaping () -> Void) {
    queue.async {
      self.shutdown()
      completionHandler()
    }
  }

  private func fail(_ id: UUID) {
    guard session == id else { return }
    let wasRunning = startReply == nil
    shutdown()
    if wasRunning { cancelTunnelWithError(unavailable) }
  }

  private func shutdown() {
    session = nil
    monitor?.cancel()
    monitor = nil
    engine?.stop()
    engine = nil
    let reply = startReply
    startReply = nil
    reply?(unavailable)
  }
}
