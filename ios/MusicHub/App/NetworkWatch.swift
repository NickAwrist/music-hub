import Network

/// Notifies when active network interfaces or gateways change, including Tailscale coming up.
@MainActor
final class NetworkWatch {
    private let monitor = NWPathMonitor()
    private var last: [String]?

    init(onChange: @escaping @MainActor () -> Void) {
        monitor.pathUpdateHandler = { [weak self] path in
            let network = path.status == .satisfied
                ? path.availableInterfaces.map(\.name) + path.gateways.map(\.debugDescription) : []
            MainActor.assumeIsolated {
                guard let self else { return }
                defer { self.last = network }
                if let last = self.last, last != network, !network.isEmpty { onChange() }
            }
        }
        monitor.start(queue: .main)
    }

    deinit { monitor.cancel() }
}
