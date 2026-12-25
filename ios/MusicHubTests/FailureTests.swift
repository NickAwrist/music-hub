import Connect
import Foundation
import Security
import Testing

@testable import MusicHub

@MainActor
struct FailureTests {
    private let log = ConnectionLog(file: nil)
    private let file = URL.temporaryDirectory.appending(path: UUID().uuidString)

    @Test func deleteChecksKeychainStatus() throws {
        let denied = PairingStore(deleteItem: { _ in errSecInteractionNotAllowed })
        #expect(throws: HubError(keychain: errSecInteractionNotAllowed)) { try denied.clear() }
        try PairingStore(deleteItem: { _ in errSecItemNotFound }).clear()
    }

    @Test func unreadableCommandsAreNotNew() throws {
        try Data("broken".utf8).write(to: file)
        var now = ContinuousClock.now
        let store = CommandStore(file: file, errors: ErrorHandler(log: log), clock: { now })
        #expect(store.known("uncertain") != .new)
        #expect(log.entries.last?.text.contains("Reading commands") == true)
        now += .seconds(74)
        #expect(store.known("uncertain") != .new)
        now += .seconds(2)
        #expect(store.known("fresh") == .new)
        try store.begin(.with { $0.id = "fresh" })
        #expect(CommandStore(file: file, errors: ErrorHandler(log: log)).known("fresh") == .unfinished)
    }

    @Test func failedSaveDoesNotCommitACommand() throws {
        let store = CommandStore(file: file.appending(path: "commands.json"), errors: ErrorHandler(log: log))
        #expect(throws: HubError.self) {
            try store.begin(
                .with {
                    $0.id = "first"
                    $0.sequence = 42
                    $0.play = .init()
                })
        }
        #expect(store.lastPlaySequence == 0)
        try FileManager.default.createDirectory(at: file, withIntermediateDirectories: true)
        #expect(store.known("first") == .new)
        try store.begin(
            .with {
                $0.id = "first"
                $0.sequence = 42
                $0.play = .init()
            })
        #expect(store.lastPlaySequence == 42)
    }

    @Test func unreadableStorageIsRetriedWithoutOverwritingHistory() throws {
        let history = file.appending(path: "commands.json")
        try FileManager.default.createDirectory(at: file, withIntermediateDirectories: true)
        let errors = ErrorHandler(log: log)
        try CommandStore(file: history, errors: errors).begin(.with { $0.id = "prior" })
        let saved = try Data(contentsOf: history)
        try FileManager.default.removeItem(at: history)
        try FileManager.default.createDirectory(at: history, withIntermediateDirectories: true)
        let store = CommandStore(file: history, errors: errors)
        #expect(store.known("prior") != .new)
        try FileManager.default.removeItem(at: history)
        try saved.write(to: history)
        #expect(store.known("prior") == .unfinished)
        #expect(store.known("other") == .new)
    }

    @Test func partialImportKeepsTheReason() {
        let reason = HubError(.noSubscription)
        let note = AppleMusicLibrary.addNote(missing: 1, total: 3, error: reason)
        #expect(note.contains("1 of 3"))
        #expect(note.contains(ErrorHandler.decide(reason).sentence!))
    }

    @Test func invalidLinkIsReportedWithoutSecrets() {
        let model = AppModel(folder: file)
        model.open(link: URL(string: "musichub://pair?code=private")!)
        #expect(model.log.entries.last?.text.contains("link") == true)
        #expect(!model.log.entries.contains { $0.text.contains("private") })
    }

    @Test func badFolderIsReported() throws {
        try Data().write(to: file)
        let model = AppModel(folder: file)
        #expect(model.log.entries.contains { $0.text.contains("folder") })
    }

    @Test func plainResourceLimitIsNotAPairingFailure() {
        let failure = HubError(ConnectError(code: .resourceExhausted, message: "x"))
        #expect(failure.reason != .hub(.tooManyTries))
        let pair = HubError(ConnectError(code: .resourceExhausted, message: "x"), pairing: true)
        #expect(pair.reason == .hub(.tooManyTries))
    }
}
