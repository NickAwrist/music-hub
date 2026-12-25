import AVFAudio
import Connect
import Foundation
import MediaPlayer

/// Normalized app error. Underlying errors are converted here and handled by `ErrorHandler`.
struct HubError: Error, Equatable {
    enum Reason: Hashable, Sendable {
        case hub(ErrorReason)
        case phone(PhoneReason)
    }

    var reason: Reason
    /// Server-provided message when present.
    var said = ""
    /// Safe log metadata (error domain/code only; never keys or pairing codes).
    var detail = ""
    var isRetryable = false

    init(_ reason: PhoneReason, detail: String = "") {
        self.reason = .phone(reason)
        self.detail = detail
    }

    init(_ reason: ErrorReason, detail: String = "", isRetryable: Bool = false) {
        self.reason = .hub(reason)
        self.detail = detail
        self.isRetryable = isRetryable
    }
}

enum PhoneReason: String, CaseIterable, Sendable {
    // The hub's address
    case notAHub, badAddress, badCode, notAPairingCode
    // The camera and the Keychain
    case cannotScan, cameraNotAllowed, cameraUnavailable, keychain, phoneLocked
    // Music
    case audioBusy, audioRefused, musicNotAllowed, noSubscription, notInAppleMusic, notInLibrary
    case appleMusicUnreachable, appleMusic, photoUnavailable, playlistChanged
    // Playing
    case nothingToPlay, mixedSources, sourceUnsupported, nothingLoaded, notStartedYet, noControls
    case didNotStart, playsAnotherSong, mustBeInFront
    // Commands
    case unknownCommand, cutShort, storage, badLink, requestLimit, changingSongs, commandHistory
    case unexpected
}

// MARK: - Conversions

extension HubError {
    init(_ reason: PhoneReason, cause: any Error) {
        self.init(reason, detail: Self.name(cause))
    }

    init(_ error: any Error) {
        switch error {
        case let error as HubError: self = error
        case let error as ConnectError: self.init(error, pairing: false)
        case is CancellationError: self.init(.canceled)
        default: self.init(.unexpected, detail: Self.name(error))
        }
    }

    init(_ error: ConnectError) { self.init(error, pairing: false) }

    init(_ error: ConnectError, pairing: Bool) {
        let infos: [Hub_V1_ErrorInfo] = error.unpackedDetails()
        if let info = infos.first {
            self.init(info.reason, detail: error.code.name, isRetryable: info.retryable)
            said = info.message
            return
        }
        let detail = [error.code.name, error.exception.map(Self.name)].compactMap(\.self).joined(separator: ", ")
        switch error.code {
        case .unavailable, .deadlineExceeded, .unknown, .ok:
            self.init(.hubUnreachable, detail: detail, isRetryable: true)
        case .canceled, .aborted: self.init(.canceled, detail: detail, isRetryable: true)
        case .unauthenticated: self.init(.unauthenticated, detail: detail)
        case .permissionDenied: self.init(.forbidden, detail: detail)
        case .unimplemented: self.init(.notAHub, detail: detail)
        case .notFound: self.init(.notFound, detail: detail)
        case .alreadyExists: self.init(.alreadyExists, detail: detail)
        case .failedPrecondition: self.init(.notReady, detail: detail)
        case .resourceExhausted:
            if pairing { self.init(.tooManyTries, detail: detail) }
            else { self.init(.requestLimit, detail: detail) }
        case .invalidArgument, .outOfRange: self.init(.invalidRequest, detail: detail)
        case .internalError, .dataLoss: self.init(.internal, detail: detail)
        }
    }

    /// Returns nil when playback started or is in progress.
    init?(notPlayed answer: Hub_V1_PlayResponse) {
        let reason: ErrorReason
        switch answer.outcome {
        case .playing, .sent, .waitingForAudio, .done: return nil
        case .phoneAsleep: reason = .phoneAsleep
        case .notFound: reason = .notFound
        case .needsChoice: reason = .ambiguous
        case .failed, .unspecified, .UNRECOGNIZED: reason = .phoneRefused
        }
        self.init(reason)
        said = answer.message
    }

    /// Returns nil when the song was added.
    init?(notAdded result: Hub_V1_AddSongResult) {
        guard !result.hasEntry else { return nil }
        if result.hasError {
            self.init(result.error.reason, isRetryable: result.error.retryable)
        } else {
            self.init(result.choices.isEmpty ? .notFound : .ambiguous)
        }
        said = result.message
    }

    /// Maps any stream termination (including clean close or cancellation) to `phoneStreamEnded`.
    init(lineEndedWith error: (any Error)?) {
        self = error.map { HubError($0) } ?? HubError(.phoneStreamEnded, isRetryable: true)
        if reason == .hub(.canceled) { reason = .hub(.phoneStreamEnded) }
    }

    init(appleMusic error: any Error) {
        // MediaPlayer wraps the underlying MPError inside a generic NSError.
        let all = [error] + (error as NSError).underlyingErrors
        let reason: PhoneReason = switch all.lazy.compactMap({ $0 as? MPError }).first?.code {
        case .permissionDenied: .musicNotAllowed
        case .cloudServiceCapabilityMissing: .noSubscription
        case .notFound: .notInAppleMusic
        case .networkConnectionFailed, .requestTimedOut: .appleMusicUnreachable
        default: .appleMusic
        }
        self.init(reason, detail: Self.name(error))
    }

    init(audioSession error: any Error) {
        let reason: PhoneReason = switch AVAudioSession.ErrorCode(rawValue: (error as NSError).code) {
        case .insufficientPriority, .isBusy: .audioBusy
        // Returned when activating a non-mixing audio session from the background.
        case .cannotInterruptOthers: .mustBeInFront
        default: .audioRefused
        }
        self.init(reason, detail: Self.name(error))
    }

    init(keychain status: OSStatus) {
        self.init(status == errSecInteractionNotAllowed ? .phoneLocked : .keychain, detail: "Keychain \(status)")
    }

    /// Log domain and code only; localized descriptions can include sensitive URLs or tokens.
    private static func name(_ error: any Error) -> String {
        let error = error as NSError
        return "\(error.domain) \(error.code)"
    }
}

extension HubError {
    mutating func explainRemoval(_ names: [String]) {
        guard reason == .hub(.notReady), !names.isEmpty else { return }
        let whereFrom = names.count == 1 ? "that playlist" : "those playlists"
        said = "This song is in \(names.formatted(.list(type: .and))). Remove it from \(whereFrom) first."
    }
}
