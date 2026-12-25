import Foundation
import Observation

/// Maintains the long-lived stream to `hubd`, reconnecting on disconnect or heartbeat timeout.
@MainActor
@Observable
final class HubLink {
    enum Status: Equatable {
        case off
        case connecting
        case connected
        case waiting
    }

    struct Timing {
        /// Disconnect threshold; `hubd` sends heartbeats every 15 seconds.
        var silence = Duration.seconds(35)
        /// Reconnect on foreground return if quiet longer than one heartbeat interval.
        var staleOnReturn = Duration.seconds(17)
        var backoff = Backoff()
    }

    private(set) var status = Status.off
    @ObservationIgnored var onConnected: (() -> Void)?
    /// Must send a playback report: `hubd` closes the stream if heartbeats go unanswered.
    @ObservationIgnored var onHeartbeat: (() -> Void)?
    @ObservationIgnored var onCommand: ((DeviceCommand) -> Void)?

    @ObservationIgnored private let connection: any HubConnection
    @ObservationIgnored private let rails: [Provider]
    @ObservationIgnored private let timing: Timing
    @ObservationIgnored private let log: ConnectionLog
    @ObservationIgnored private let errors: ErrorHandler
    @ObservationIgnored private var backoff: Backoff
    @ObservationIgnored private var loop: Task<Void, Never>?
    @ObservationIgnored private var step: Task<HubError, Never>?
    @ObservationIgnored private var reconnectReason: String?
    @ObservationIgnored private var lastHeard = ContinuousClock.now
    @ObservationIgnored private var connectedAt: ContinuousClock.Instant?

    init(connection: any HubConnection, rails: [Provider], log: ConnectionLog, errors: ErrorHandler, timing: Timing = Timing()) {
        self.connection = connection
        self.rails = rails
        self.log = log
        self.errors = errors
        self.timing = timing
        backoff = timing.backoff
    }

    func start() {
        guard loop == nil else { return }
        loop = Task { await run() }
    }

    func stop() {
        loop?.cancel()
        step?.cancel()
        loop = nil
        status = .off
    }

    func reconnect(because reason: String) {
        guard loop != nil else { return }
        backoff.reset()
        reconnectReason = reason
        step?.cancel()
    }

    func reconnectIfStale(because reason: String) {
        if status == .waiting || ContinuousClock.now - lastHeard > timing.staleOnReturn {
            reconnect(because: reason)
        }
    }

    // MARK: - Reconnect loop

    private func run() async {
        while !Task.isCancelled {
            reconnectReason = nil
            status = .connecting
            connectedAt = nil
            let error = await perform { await self.holdStream() }
            if Task.isCancelled { return }
            let ending = connectedAt.map { "Disconnected after \(($0.duration(to: .now)).components.seconds) s" }
                ?? "Could not connect"
            if let reconnectReason {
                log.add("\(ending): \(reconnectReason)")
                continue
            }
            if errors.handle(error, during: ending).pairsAgain {
                loop = nil
                status = .off
                return
            }
            status = .waiting
            let delay = backoff.next()
            _ = await perform {
                try? await Task.sleep(for: delay)
                return HubError(.canceled)
            }
        }
    }

    private func perform(_ work: @escaping @MainActor () async -> HubError) async -> HubError {
        let step = Task { await work() }
        self.step = step
        return await step.value
    }

    private func holdStream() async -> HubError {
        lastHeard = .now
        let events = connection.events(rails: rails)
        return await withTaskGroup(of: HubError.self) { group in
            group.addTask { await self.listen(to: events) }
            group.addTask { await self.waitForSilence() }
            let end = await group.next()
            group.cancelAll()
            return end ?? HubError(lineEndedWith: nil)
        }
    }

    private func listen(to events: AsyncThrowingStream<HubEvent, any Error>) async -> HubError {
        do {
            for try await event in events {
                guard !Task.isCancelled else { break }
                heard(event)
            }
            return HubError(lineEndedWith: nil)
        } catch {
            return HubError(lineEndedWith: error)
        }
    }

    private func waitForSilence() async -> HubError {
        while !Task.isCancelled {
            let quiet = ContinuousClock.now - lastHeard
            if quiet >= timing.silence {
                return HubError(.hubUnreachable, detail: "nothing heard for \(quiet.components.seconds) s")
            }
            try? await Task.sleep(for: timing.silence - quiet)
        }
        return HubError(.canceled)
    }

    private func heard(_ event: HubEvent) {
        lastHeard = .now
        if status != .connected {
            status = .connected
            connectedAt = .now
            backoff.reset()
            log.add("Connected")
            onConnected?()
        }
        switch event {
        case .heartbeat:
            log.add("Heartbeat")
            onHeartbeat?()
        case .command(let command): onCommand?(command)
        }
    }
}
