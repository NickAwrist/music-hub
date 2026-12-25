import Foundation
import Testing

@testable import MusicHub

@MainActor
struct HubReporterTests {
    private let connection = FakeConnection()
    private let file = URL.temporaryDirectory.appending(path: "\(UUID()).json")

    private func make() -> (reporter: HubReporter, store: CommandStore) {
        let store = CommandStore(file: file, errors: ErrorHandler(log: ConnectionLog(file: nil)))
        let reporter = HubReporter(
            connection: connection, store: store, errors: ErrorHandler(log: ConnectionLog(file: nil)),
            backoff: Backoff(first: .milliseconds(2), longest: .milliseconds(4)))
        return (reporter, store)
    }

    private func finish(_ id: String, _ parts: (reporter: HubReporter, store: CommandStore)) {
        do { try parts.store.begin(.with { $0.id = id }) } catch { Issue.record(error) }
        parts.reporter.sendFinished(.with {
            $0.commandID = id
            $0.playlistContents.complete = true
        })
    }

    @Test(arguments: [ErrorReason.internal, .notReady, .tooManyTries])
    func aPassingFailureOfTheHubLosesNothing(_ reason: ErrorReason) async {
        connection.refusesResults = HubError(reason)
        finish("c1", make())
        await eventually("tried again") { connection.refusals >= 2 }
        connection.refusesResults = nil
        await eventually("sent") { connection.results.map(\.commandID) == ["c1"] }
    }

    @Test func aMessageTheHubNeverTakesDoesNotBlockTheRest() async {
        connection.refusesResults = HubError(.internal)
        let parts = make()
        finish("c1", parts)
        await eventually("given up") { connection.refusals == 10 }
        connection.refusesResults = nil
        finish("c2", parts)
        await eventually("sent") { connection.results.map(\.commandID) == ["c2"] }
    }

    @Test func nothingGoesOutAfterThePairingEnded() async {
        let parts = make()
        parts.reporter.stop()
        finish("c1", parts)
        parts.reporter.send(PlaybackReport())
        parts.reporter.flush()
        try? await Task.sleep(for: .milliseconds(50))
        #expect(connection.results.isEmpty)
        #expect(connection.playback.isEmpty)
    }

    @Test func onlyTheLatestAnswersKeepTheirPlaylists() async {
        let parts = make()
        for number in 1...7 { finish("c\(number)", parts) }
        await eventually("sent") { connection.results.count == 7 }
        parts.reporter.sendAgain("c1")
        parts.reporter.sendAgain("c7")
        await eventually("sent again") { connection.results.count == 9 }
        #expect(connection.results[7].payload == nil)
        #expect(connection.results[8].payload != nil)
    }
}
