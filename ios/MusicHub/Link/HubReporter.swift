import Foundation

/// Serializes outbound playback and command-result reports to `hubd` with retry backoff.
/// Persistent results live in `CommandStore`; only the latest playback state is kept in memory.
@MainActor
final class HubReporter {
    private let connection: any HubConnection
    private let store: CommandStore
    private let errors: ErrorHandler
    private let firstBackoff: Backoff
    private var backoff: Backoff
    private var playback: PlaybackReport?
    private var interim: ResultReport?
    private var pump: Task<Void, Never>?
    private var isStopped = false
    /// Max non-unreachable rejections before dropping a message so queued messages are not blocked.
    private let triesPerMessage = 10

    init(connection: any HubConnection, store: CommandStore, errors: ErrorHandler, backoff: Backoff = Backoff()) {
        self.connection = connection
        self.store = store
        self.errors = errors
        self.backoff = backoff
        firstBackoff = backoff
    }

    func send(_ playback: PlaybackReport) {
        self.playback = playback
        wake()
    }

    func sendInterim(_ result: ResultReport) {
        interim = result
        wake()
    }

    func sendFinished(_ result: ResultReport) {
        if interim?.commandID == result.commandID { interim = nil }
        store.finish(result)
        wake()
    }

    func sendAgain(_ commandID: String) {
        store.deliver(again: commandID)
        wake()
    }

    func flush() {
        pump?.cancel()
        pump = nil
        backoff = firstBackoff
        wake()
    }

    /// Permanently stops reporting so an ended session cannot send with a stale device key.
    func stop() {
        isStopped = true
        pump?.cancel()
        pump = nil
        playback = nil
        interim = nil
    }

    private func wake() {
        guard pump == nil, !isStopped else { return }
        pump = Task {
            var isFailing = false
            var refusals = 0
            while !Task.isCancelled, let message = nextMessage {
                do throws(HubError) {
                    try await send(message)
                    remove(message)
                    backoff.reset()
                    isFailing = false
                    refusals = 0
                } catch {
                    if Task.isCancelled { return }
                    // Log only the first failure in a consecutive outage.
                    let decision = isFailing
                        ? ErrorHandler.decide(error) : errors.handle(error, during: "Reporting to your server")
                    isFailing = true
                    if decision.pairsAgain { return }
                    if error.reason != .hub(.hubUnreachable) { refusals += 1 }
                    if decision.retries, refusals < triesPerMessage {
                        try? await Task.sleep(for: backoff.next())
                    } else {
                        // Server rejected this message permanently; drop it to unblock later reports.
                        remove(message)
                        refusals = 0
                    }
                }
            }
            if !Task.isCancelled { pump = nil }
        }
    }

    private enum Message {
        case interim(ResultReport)
        case playback(PlaybackReport)
        case result(ResultReport)
    }

    private var nextMessage: Message? {
        interim.map(Message.interim) ?? playback.map(Message.playback) ?? store.nextUndelivered.map(Message.result)
    }

    private func send(_ message: Message) async throws(HubError) {
        switch message {
        case .interim(let report), .result(let report): try await connection.send(report)
        case .playback(let report): try await connection.send(report)
        }
    }

    /// Drops `message` only if no newer state replaced it while in flight.
    private func remove(_ message: Message) {
        switch message {
        case .interim(let report): if interim == report { interim = nil }
        case .playback(let report): if playback == report { playback = nil }
        case .result(let report): store.markDelivered(report.commandID)
        }
    }
}
