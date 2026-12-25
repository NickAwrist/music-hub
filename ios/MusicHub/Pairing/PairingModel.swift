import Foundation
import Observation

/// Drives the server pairing form and QR scan flow.
@MainActor
@Observable
final class PairingModel {
    typealias Pair = (_ address: URL, _ code: String) async throws(HubError) -> Pairing

    var address = ""
    var code = ""
    private(set) var problem: String?
    private(set) var isPairing = false

    @ObservationIgnored private let errors: ErrorHandler
    @ObservationIgnored private let pair: Pair
    @ObservationIgnored private let onPaired: (Pairing) throws -> Void
    /// Active request token; newer requests supersede older ones.
    @ObservationIgnored private var latest: UUID?
    @ObservationIgnored private var inProgress: PairingLink?

    init(
        problem: String? = nil, errors: ErrorHandler, pair: @escaping Pair,
        onPaired: @escaping (Pairing) throws -> Void
    ) {
        self.problem = problem
        self.errors = errors
        self.pair = pair
        self.onPaired = onPaired
    }

    func use(_ link: PairingLink) async {
        address = link.address.absoluteString
        code = link.code
        await connect()
    }

    func use(scanned text: String) async {
        guard let link = URL(string: text).flatMap(PairingLink.init) else {
            return show(HubError(.notAPairingCode))
        }
        await use(link)
    }

    func connect() async {
        guard let address = PairingLink.address(address) else {
            return show(HubError(.badAddress))
        }
        guard let code = PairingLink.code(code) else {
            return show(HubError(.badCode))
        }
        // Deduplicate identical in-flight pairing requests because codes are single-use.
        let link = PairingLink(address: address, code: code)
        guard link != inProgress else { return }
        inProgress = link
        let request = UUID()
        latest = request
        problem = nil
        isPairing = true
        do {
            let pairing = try await pair(address, code)
            guard latest == request else { return }
            try onPaired(pairing)
        } catch {
            guard latest == request else { return }
            show(error)
        }
        isPairing = false
        inProgress = nil
    }

    func cancel() {
        latest = nil
        isPairing = false
        inProgress = nil
    }

    func clearProblem() { problem = nil }

    func show(_ error: any Error) {
        problem = errors.handle(error, during: "Pairing").sentence
    }
}
