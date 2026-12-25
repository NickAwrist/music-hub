import Foundation

/// Maps errors to user messages, log entries, retry decisions, and command statuses.
@MainActor
final class ErrorHandler {
    struct Decision: Equatable {
        /// User-facing message, or nil if no message should be shown.
        var sentence: String?
        var retries = false
        var pairsAgain = false
        var status = CommandStatus.failed
    }

    private let log: ConnectionLog
    private var onPairAgain: ((String) -> Void)?

    init(log: ConnectionLog, onPairAgain: ((String) -> Void)? = nil) {
        self.log = log
        self.onPairAgain = onPairAgain
    }

    /// Logs the error under `activity`, triggers re-pairing if needed, and returns the decision.
    @discardableResult
    func handle(_ error: any Error, during activity: String, persist: Bool = true) -> Decision {
        let error = HubError(error)
        let decision = Self.decide(error)
        guard let sentence = decision.sentence else { return decision }
        let detail = error.detail.isEmpty || sentence.contains(error.detail) ? "" : " [\(error.detail)]"
        log.add("\(activity): \(sentence)\(detail)", persist: persist)
        if decision.pairsAgain {
            let pairAgain = onPairAgain
            onPairAgain = nil
            pairAgain?(sentence)
        }
        return decision
    }

    /// Clears the re-pair callback when a session ends so in-flight errors do not affect a new session.
    func close() { onPairAgain = nil }

    static let audioWait = "Another app or call is using audio."
    static let audioExpired = "Another app held audio too long, so playback timed out."

    // MARK: - Decision table

    static func decide(_ error: any Error) -> Decision {
        let error = HubError(error)
        var decision = switch error.reason {
        case .hub(let reason): decide(reason, said: error.said)
        case .phone(let reason): decide(reason, detail: error.detail)
        }
        decision.retries = decision.retries || error.isRetryable
        return decision
    }

    /// Prefers the server message except for connection and auth errors where the app provides local guidance.
    private static func decide(_ reason: ErrorReason, said: String) -> Decision {
        func hub(_ fallback: String, retries: Bool = false) -> Decision {
            Decision(sentence: said.isEmpty ? fallback : said, retries: retries)
        }
        return switch reason {
        case .canceled:
            Decision(retries: true)
        case .hubUnreachable:
            Decision(
                sentence: "The phone cannot reach your server. Check the address and connection.",
                retries: true)
        case .unauthenticated:
            Decision(
                sentence: "Your server no longer knows this phone. Pair it again with “hub pair”.",
                pairsAgain: true)
        case .pairingCodeRejected:
            Decision(sentence: "That code is wrong or has expired. Run “hub pair” on your server for a new one.")
        case .tooManyTries:
            Decision(
                sentence: "Too many wrong codes. Wait a few minutes, then run “hub pair” on your server again.",
                retries: true)
        case .phoneStreamEnded:
            Decision(sentence: "Your server closed the connection.", retries: true)
        case .timeout: hub("Your server took too long.")
        case .invalidRequest: hub("Your server did not understand the request.")
        case .notFound: hub("Your server does not have that any more.")
        case .ambiguous: hub("That name fits more than one.")
        case .alreadyExists: hub("That name is already taken.")
        case .notReady: hub("This action requires another step first.", retries: true)
        case .forbidden: hub("This phone is not allowed to do that.")
        case .phoneAsleep: hub("No phone is connected.")
        case .phoneNoAnswer: hub("The phone did not answer.")
        case .phoneRefused: hub("The phone could not do it.")
        case .phoneUnsupported: hub("This phone cannot play that kind of song.")
        case .searchUnavailable: hub("Apple’s search is not available right now.")
        case .internal: hub("Something went wrong on your server.", retries: true)
        case .unspecified, .UNRECOGNIZED: hub("Something went wrong on your server.")
        }
    }

    private static func decide(_ reason: PhoneReason, detail: String) -> Decision {
        switch reason {
        case .notAHub: Decision(sentence: "There is no music hub at that address.")
        case .badAddress: Decision(sentence: "That address does not look right. “hub pair” on your server shows it.")
        case .badCode: Decision(sentence: "The code is six digits.")
        case .notAPairingCode:
            Decision(sentence: "That is not a Music Hub code. Run “hub pair” on your server and scan the square it shows.")
        case .cannotScan: Decision(sentence: "This phone cannot scan codes. Type the address and the code instead.")
        case .photoUnavailable: Decision(sentence: "This photo couldn’t be used. Choose another photo.")
        case .playlistChanged: Decision(sentence: "This playlist changed elsewhere. Check the latest version and edit it again.")
        case .cameraNotAllowed:
            Decision(sentence: "Music Hub may not use the camera. Allow it in the Settings app, or type the address and the code.")
        case .cameraUnavailable:
            Decision(sentence: "The camera is not available right now. Type the address and the code instead.")
        case .keychain: Decision(sentence: "The phone’s Keychain did not work (\(detail)). Try again.")
        case .phoneLocked: Decision(sentence: "The phone has to be unlocked once after a restart.")

        case .audioBusy: Decision(sentence: audioWait, retries: true)
        case .audioRefused: Decision(sentence: "iOS did not grant audio access to Music Hub.")
        case .musicNotAllowed:
            Decision(sentence: "Music Hub is not allowed to use Apple Music on this phone.", status: .notAllowed)
        case .noSubscription:
            Decision(
                sentence: "This phone’s Apple Account has no Apple Music subscription, or Sync Library is off.",
                status: .notAllowed)
        case .notInAppleMusic:
            Decision(sentence: "Apple Music does not have this in the phone’s country.", status: .unavailable)
        case .notInLibrary:
            Decision(sentence: "That playlist is not in this phone’s library.", status: .unavailable)
        case .appleMusicUnreachable: Decision(sentence: "The phone could not reach Apple Music.")
        case .appleMusic: Decision(sentence: "Apple Music could not do this (\(detail)).")

        case .nothingToPlay: Decision(sentence: "There was no song to play.", status: .unavailable)
        case .mixedSources: Decision(sentence: "The songs do not all play from the same place.")
        case .sourceUnsupported: Decision(sentence: "This phone cannot play that source.", status: .unavailable)
        case .nothingLoaded: Decision(sentence: "Nothing is loaded to play.")
        case .notStartedYet: Decision(sentence: "The song has not started yet.")
        case .noControls: Decision(sentence: "This source cannot be controlled.")
        case .didNotStart: Decision(sentence: "The player did not start the song.")
        case .mustBeInFront:
            Decision(sentence: "iOS lets the app’s own player start only while Music Hub is open. Choose the Music app’s player in Settings.")
        case .playsAnotherSong: Decision(sentence: "The player says it is playing another song instead: \(detail).")

        case .unknownCommand: Decision(sentence: "This app does not know that command.")
        case .cutShort: Decision(sentence: "The app stopped while working on this.")
        case .storage: Decision(sentence: "Music Hub couldn’t read or save its data on this iPhone. Try again.")
        case .commandHistory: Decision(sentence: "The command history is damaged. Try again in a little over a minute.")
        case .badLink: Decision(sentence: "This pairing link is invalid. Get a new link from your server.")
        case .requestLimit: Decision(sentence: "The request exceeded a server limit. Try a smaller request.")
        case .changingSongs: Decision(sentence: "Songs are still changing. Try again in a moment.")
        case .unexpected: Decision(sentence: "Something went wrong on the phone (\(detail)).")
        }
    }
}
