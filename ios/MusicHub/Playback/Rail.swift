import Foundation

/// Playback backend used by `Player`; hides the underlying music service.
@MainActor
protocol Rail: AnyObject {
    var provider: Provider { get }
    /// Callback for player state updates; each report carries its originating attempt ID.
    var onReport: ((RailReport) -> Void)? { get set }

    /// Starts `run` for `attempt`. Returning does not confirm playback (only `onReport` does).
    /// Throws `CancellationError` if superseded by a newer call.
    func play(_ run: PlayRun, attempt: UUID) async throws
    /// Appends `run` to the active queue without interrupting the current track.
    func append(_ run: PlayRun) async throws
    /// Emits a fresh player state update via `onReport` before returning.
    func refresh()
    func stop()
}

@MainActor
protocol TransportControl: AnyObject {
    /// True if the underlying player is producing audio, including playback started outside the app or from a prior launch.
    var isSounding: Bool { get }
    func pause()
    /// Throws if another app or a call holds the audio session.
    func resume() throws
    func next()
    func previous()
}

struct RailReport: Equatable, Sendable {
    enum State: Sendable {
        case playing, paused, stopped
        /// Another app or a call interrupted audio.
        case interrupted
    }

    var attempt: UUID
    var state: State
    /// Track ID reported by the player, or empty if unknown.
    var externalID = ""
    var title = ""
    var artist = ""
    /// Zero-based index across all tracks in the attempt, including appended runs.
    var index: Int?
    var position: TimeInterval = 0
}

struct CommandOutcome: Equatable, Sendable {
    var status: CommandStatus
    var message = ""
    /// Underlying `HubError` for logging via `ErrorHandler`.
    var error: HubError?

    init(_ status: CommandStatus, _ message: String = "") {
        self.status = status
        self.message = message
    }

    @MainActor
    init(_ error: any Error) {
        let decision = ErrorHandler.decide(error)
        self.init(decision.status, decision.sentence ?? "")
        self.error = HubError(error)
    }
}

@MainActor
protocol Seekable {
    func seek(to seconds: TimeInterval)
}
