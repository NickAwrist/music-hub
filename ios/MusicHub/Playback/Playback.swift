import Foundation
import Observation

/// Shows pending local playback requests until the rail reports playback.
@Observable @MainActor
final class Playback {
    private let player: Player
    private let errors: ErrorHandler
    private let confirmationLimit: Duration
    private var pending: NowPlaying?
    private var requestID: UUID?
    private var playerBeforeRequest = NowPlaying()
    @ObservationIgnored private var request: Task<Void, Never>?
    private var closed = false
    private var waitingForSheet = false
    private var retryCommand: String?
    private var retryAction: (() -> Void)?
    var presented = false {
        didSet {
            guard oldValue != presented else { return }
            controlError = nil
            miniError = nil
            if !presented && now.state == .failed { clearFailure() }
        }
    }
    var controlError: String?
    var miniError: String?
    var now: NowPlaying { pending ?? player.now }
    var upcoming: [Song] { player.upcoming }

    init(player: Player, errors: ErrorHandler, confirmationLimit: Duration = .seconds(20)) {
        self.confirmationLimit = confirmationLimit
        self.player = player
        self.errors = errors
        player.onTransport = { [weak self] in self?.cancelRequest() }
    }

    private func cancelRequest() {
        requestID = nil
        pending = nil
        request?.cancel()
        request = nil
    }

    private func clearFailure() {
        cancelRequest()
        retryAction = nil
        retryCommand = nil
        player.dismissFailure()
    }

    func close() {
        closed = true
        player.onTransport = nil
        cancelRequest()
        retryAction = nil
        waitingForSheet = false
        presented = false
    }

    func sheetDismissed() {
        guard waitingForSheet else { return }
        waitingForSheet = false
        presented = now.state != .stopped
    }

    func start(_ song: Song, afterSheet: Bool = false, send: @escaping () async throws(HubError) -> Void) {
        guard !closed else { return }
        cancelRequest()
        let id = UUID()
        playerBeforeRequest = player.now
        retryCommand = nil
        requestID = id
        pending = NowPlaying(state: .loading, provider: song.provider, song: song)
        waitingForSheet = afterSheet
        if !afterSheet { presented = true }
        retryAction = { [weak self] in self?.start(song, send: send) }
        request = Task {
            guard requestID == id else { return }
            do {
                try await send()
                // The hub may have sent the command to another connected phone.
                guard requestID == id else { return }
                try await Task.sleep(for: confirmationLimit)
                throw HubError(.didNotStart)
            } catch {
                guard requestID == id else { return }
                requestID = nil
                request = nil
                if let message = errors.handle(error, during: "Starting playback").sentence,
                    presented || waitingForSheet
                {
                    pending?.state = .failed
                    pending?.message = message
                } else {
                    pending = nil
                }
            }
        }
    }

    func reported(_ report: NowPlaying) {
        guard let pending else { return }
        // Ignore heartbeats and loading updates from the previous command while a new request is pending.
        if report.commandID == playerBeforeRequest.commandID {
            if pending.state == .loading {
                let interrupted = report.state == .stopped || report.state == .paused
                guard interrupted && report.state != playerBeforeRequest.state else { return }
            } else if !report.isActive && report.state == playerBeforeRequest.state {
                return
            }
        }
        if report.state == .loading, pending.song?.id == report.song?.id {
            retryCommand = report.commandID
        } else {
            retryAction = nil
        }
        cancelRequest()
    }

    func retry(using hub: any HubMusic) {
        if pending != nil || retryCommand == now.commandID {
            retryAction?()
        } else if let song = now.song {
            start(song) { () throws(HubError) in try await hub.play(song: song.id) }
        }
    }

    func control(_ action: TransportAction) {
        guard !closed else { return }
        if let error = player.control(action).error {
            let message = errors.handle(error, during: "Controlling playback").sentence
            if presented { controlError = message } else { miniError = message }
        }
    }

    func seek(_ seconds: Double, for track: NowPlaying) {
        guard !closed else { return }
        player.seek(seconds, for: track)
    }
}

extension NowPlaying {
    var displayTitle: String { title.isEmpty ? song?.title ?? "" : title }
    var displayArtist: String { artist.isEmpty ? song?.artist ?? "" : artist }
    var duration: Double { Double(song?.durationMs ?? 0) / 1000 }
    var starting: Bool { state == .loading || state == .waitingForAudio }

    func elapsed(at date: Date) -> Double {
        min(duration, position + (state == .playing ? max(0, date.timeIntervalSince(observedAt)) : 0))
    }
}
