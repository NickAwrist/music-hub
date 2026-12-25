import Connect
import Foundation
import MediaPlayer
import Testing

@testable import MusicHub

@MainActor
struct ErrorHandlerTests {
    /// Builds a ConnectError carrying a serialized Hub_V1_ErrorInfo detail.
    private func fromHub(_ reason: ErrorReason, _ message: String = "The hub’s words.", retryable: Bool = false) throws -> HubError {
        let info = Hub_V1_ErrorInfo.with { $0.reason = reason; $0.message = message; $0.retryable = retryable }
        let json: [String: Any] = [
            "code": "aborted", "message": "for the hub's log only",
            "details": [["type": "hub.v1.ErrorInfo", "value": try info.serializedData().base64EncodedString()]],
        ]
        return HubError(ConnectError.from(
            code: .aborted, headers: nil, trailers: nil, source: try JSONSerialization.data(withJSONObject: json)))
    }

    /// Reasons that use local app copy; all other reasons prefer the server message.
    private let ownWords: Set<ErrorReason> = [
        .hubUnreachable, .unauthenticated, .pairingCodeRejected, .tooManyTries, .phoneStreamEnded,
    ]
    private let retried: Set<ErrorReason> = [
        .canceled, .hubUnreachable, .phoneStreamEnded, .notReady, .tooManyTries, .internal,
    ]

    @Test(arguments: ErrorReason.allCases)
    func decidesOnEveryReasonOfTheContract(_ reason: ErrorReason) throws {
        let error = try fromHub(reason)
        #expect(error.reason == .hub(reason))
        let decision = ErrorHandler.decide(error)
        #expect(decision.pairsAgain == (reason == .unauthenticated))
        #expect(decision.retries == retried.contains(reason))
        #expect(ErrorHandler.decide(try fromHub(reason, retryable: true)).retries)

        let wordless = ErrorHandler.decide(try fromHub(reason, "")).sentence
        if reason == .canceled {
            #expect(decision.sentence == nil)
        } else if ownWords.contains(reason) {
            #expect(decision.sentence == wordless)
        } else {
            #expect(decision.sentence == "The hub’s words.")
            #expect(wordless?.isEmpty == false)
        }
    }

    @Test(arguments: PhoneReason.allCases)
    func decidesOnEveryReasonOfThePhone(_ reason: PhoneReason) {
        let decision = ErrorHandler.decide(HubError(reason, detail: "x"))
        let statuses: [PhoneReason: CommandStatus] = [
            .musicNotAllowed: .notAllowed, .noSubscription: .notAllowed,
            .notInAppleMusic: .unavailable, .notInLibrary: .unavailable,
            .nothingToPlay: .unavailable, .sourceUnsupported: .unavailable,
        ]
        #expect(decision.sentence?.isEmpty == false)
        #expect(decision.status == statuses[reason] ?? .failed)
        #expect(decision.retries == (reason == .audioBusy))
        #expect(!decision.pairsAgain)
    }

    @Test(arguments: [
        (Code.unavailable, HubError.Reason.hub(.hubUnreachable)),
        (.deadlineExceeded, .hub(.hubUnreachable)),
        (.unauthenticated, .hub(.unauthenticated)),
        (.unimplemented, .phone(.notAHub)),
        (.internalError, .hub(.internal)),
    ])
    func goesByTheCodeWhenTheHubGaveNoReason(_ code: Code, _ reason: HubError.Reason) {
        #expect(HubError(ConnectError(code: code, message: "x")).reason == reason)
    }

    @Test func readsTheSystemsErrors() {
        let denied = NSError(domain: MPErrorDomain, code: MPError.Code.permissionDenied.rawValue)
        #expect(HubError(appleMusic: denied).reason == .phone(.musicNotAllowed))
        let wrapped = NSError(domain: "Private", code: 6, userInfo: [NSUnderlyingErrorKey: denied])
        #expect(HubError(appleMusic: wrapped).reason == .phone(.musicNotAllowed))
        #expect(HubError(appleMusic: NSError(domain: "Private", code: 6)).reason == .phone(.appleMusic))
        #expect(HubError(keychain: errSecInteractionNotAllowed).reason == .phone(.phoneLocked))
        #expect(HubError(keychain: errSecDuplicateItem).reason == .phone(.keychain))
    }

    @Test func aLineThatEndsPlainlyIsReopened() {
        for end in [nil, ConnectError.canceled()] {
            #expect(HubError(lineEndedWith: end).reason == .hub(.phoneStreamEnded))
        }
    }

    @Test func logsOnceWithoutWhatTheTransportQuoted() {
        let log = ConnectionLog(file: nil)
        let errors = ErrorHandler(log: log)
        let secret = NSError(domain: "Net", code: 7, userInfo: [NSLocalizedDescriptionKey: "Bearer s3cret"])
        errors.handle(ConnectError(code: .unavailable, message: "Bearer s3cret", exception: secret), during: "Loading")
        #expect(log.entries.count == 1)
        #expect(log.entries[0].text.hasPrefix("Loading: "))
        #expect(log.entries[0].text.hasSuffix("[unavailable, Net 7]"))
        errors.handle(HubError(.canceled), during: "Loading")
        #expect(log.entries.count == 1)
    }

    @Test func goesBackToPairingOnceAndNeverAfterTheSessionClosed() {
        var sentences: [String] = []
        let errors = ErrorHandler(log: ConnectionLog(file: nil)) { sentences.append($0) }
        errors.handle(HubError(.unauthenticated), during: "a")
        errors.handle(HubError(.unauthenticated), during: "b")
        #expect(sentences.count == 1)

        let closed = ErrorHandler(log: ConnectionLog(file: nil)) { sentences.append($0) }
        closed.close()
        closed.handle(HubError(.unauthenticated), during: "c")
        #expect(sentences.count == 1)
    }
}
