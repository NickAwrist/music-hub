import Foundation

/// Current playback state displayed in the UI and sent to the server.
struct NowPlaying: Equatable, Sendable {
    var state = PlayerState.stopped
    var commandID = ""
    var provider = Provider.unspecified
    var index = 0
    /// Populated only from player reports, never from the requested track.
    var externalID = ""
    var title = ""
    var artist = ""
    /// Server `Song` record used for UI artwork and metadata.
    var song: Song?
    var position: TimeInterval = 0
    var observedAt = Date.distantPast
    var message = ""

    var logLine: String {
        let state = switch state {
        case .loading: "starting"
        case .playing: "playing"
        case .paused: "paused"
        case .stopped: "stopped"
        case .waitingForAudio: "waiting for audio"
        case .failed: "failed"
        case .unspecified, .UNRECOGNIZED: "unknown"
        }
        return title.isEmpty ? "Player: \(state)" : "Player: \(state), “\(title)”"
    }

    var isActive: Bool { state != .stopped && state != .failed }

    func report(deviceID: String) -> PlaybackReport {
        .with {
            $0.deviceID = deviceID
            $0.commandID = commandID
            $0.state = state
            $0.itemIndex = Int32(clamping: index)
            $0.externalID = externalID
            $0.title = title
            $0.artist = artist
            $0.provider = provider
            $0.positionMs = Int64(position * 1000)
            $0.observedAt = .init(date: observedAt)
            $0.message = message
        }
    }
}
