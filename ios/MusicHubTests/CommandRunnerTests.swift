import Foundation
import Testing

@testable import MusicHub

@MainActor
struct CommandRunnerTests {
    let rail = FakeRail()
    let connection = FakeConnection()
    let file = URL.temporaryDirectory.appending(path: "\(UUID()).json")

    /// Simulates an app launch; subsequent calls read state persisted to `file`.
    private func launch() -> CommandRunner {
        let log = ConnectionLog(file: nil)
        let errors = ErrorHandler(log: log)
        let store = CommandStore(file: file, errors: errors)
        let reporter = HubReporter(
            connection: connection, store: store, errors: errors,
            backoff: Backoff(first: .milliseconds(10), longest: .milliseconds(20)))
        return CommandRunner(
            deviceID: "phone", player: Player(rails: [rail]), library: FakeLibrary(),
            store: store, reporter: reporter, log: log, errors: errors)
    }

    private func play(_ id: String, _ sequence: Int64, song: String = "a", expires: TimeInterval = 60) -> DeviceCommand {
        .with {
            $0.id = id
            $0.sequence = sequence
            $0.expiresAt = .init(date: .now + expires)
            $0.play = run(song)
        }
    }

    private func finishPlay(_ runner: CommandRunner, _ command: DeviceCommand) async {
        runner.handle(command)
        await eventually("asked the rail") { rail.plays.count == 1 }
        rail.say(.playing, "a")
        await eventually("answered") { connection.results.count == 1 }
    }

    @Test func failedRecordingRefusesPlaybackAndRecovers() async throws {
        let runner = launch()
        try FileManager.default.createDirectory(at: file, withIntermediateDirectories: true)
        runner.handle(play("unsafe", 1))
        await eventually("refused") { self.connection.results.first?.status == .failed }
        #expect(rail.plays.isEmpty)
        try FileManager.default.removeItem(at: file)
        runner.handle(play("safe", 2))
        await eventually("played after repair") { self.rail.plays.count == 1 }
        runner.close()
    }

    @Test func aRepeatGetsTheFirstAnswerAndPlaysOnce() async {
        let runner = launch()
        await finishPlay(runner, play("c1", 1))
        runner.handle(play("c1", 1))
        await eventually("answered again") { connection.results.count == 2 }
        #expect(connection.results.map(\.status) == [.done, .done])
        #expect(rail.plays.count == 1)
    }

    @Test func aRepeatAfterARelaunchPlaysNothing() async {
        await finishPlay(launch(), play("c1", 1))
        launch().handle(play("c1", 1, expires: -5))
        await eventually("answered again") { connection.results.count == 2 }
        #expect(connection.results[1] == connection.results[0])
        #expect(rail.plays.count == 1)
    }

    @Test func aCommandCutShortByARelaunchIsNotPlayedAgain() async {
        launch().handle(play("c1", 1))
        await eventually("asked the rail") { rail.plays.count == 1 }
        launch().handle(play("c1", 1))
        await eventually("answered") { connection.results.count == 1 }
        #expect(connection.results[0].status == .failed)
        #expect(rail.plays.count == 1)
    }

    @Test func aRepeatWhileWorkingWaitsForTheOneAnswer() async {
        let runner = launch()
        runner.handle(play("c1", 1))
        await finishPlay(runner, play("c1", 1))
        #expect(rail.plays.count == 1)
        #expect(connection.results.map(\.status) == [.done])
    }

    @Test func aLateCommandIsExpired() async {
        launch().handle(play("c1", 1, expires: -1))
        await eventually("answered") { connection.results.count == 1 }
        #expect(connection.results[0].status == .expired)
        #expect(rail.plays.isEmpty)
    }

    @Test func anOlderPlayIsSupersededEvenAfterARelaunch() async {
        await finishPlay(launch(), play("c5", 5))
        launch().handle(play("c4", 4))
        await eventually("answered") { connection.results.count == 2 }
        #expect(connection.results[1].status == .superseded)
        #expect(rail.plays.count == 1)
    }

    @Test func tellsTheHubItIsWaitingAndThenTheOutcome() async {
        rail.errors = [HubError(.audioBusy)]
        let runner = launch()
        runner.handle(play("c1", 1))
        await eventually("waiting") { connection.results.count == 1 }
        #expect(connection.results[0].status == .waitingForAudio)
        runner.handle(play("c2", 2))
        await eventually("replaced") { connection.results.count == 2 }
        #expect(connection.results[1].commandID == "c1")
        #expect(connection.results[1].status == .superseded)
    }

    @Test func anAnswerOutlivesAnOutage() async {
        connection.isDown = true
        let runner = launch()
        runner.handle(play("c1", 1, expires: -1))
        try? await Task.sleep(for: .milliseconds(50))
        #expect(connection.results.isEmpty)
        connection.isDown = false
        await eventually("sent once back") { connection.results.count == 1 }
    }

    @Test func libraryAnswersCarryTheirContents() async {
        let runner = launch()
        runner.handle(.with { $0.id = "l1"; $0.listLibrary = .init() })
        await eventually("list") { connection.results.count == 1 }
        #expect(connection.results[0].libraryPlaylists.playlists.map(\.name) == ["Road"])
        runner.handle(.with { $0.id = "l2"; $0.readLibraryPlaylist.externalID = "9" })
        await eventually("read") { connection.results.count == 2 }
        #expect(connection.results[1].status == .unavailable)
        #expect(connection.results[1].payload == nil)
    }
}

extension CommandRunnerTests {
    @Test func closingStopsPendingPlaybackAndIgnoresLateRailNews() async {
        let runner = launch()
        runner.handle(play("pending", 1))
        await eventually("asked") { !rail.plays.isEmpty }
        runner.close()
        rail.say(.playing, "a")
        await Task.yield()
        #expect(rail.actions == ["stop"])
        #expect(connection.results.isEmpty)
    }

    @Test func closeBeforeDispatchCannotStartPlayback() async {
        let runner = launch()
        runner.handle(play("old", 1))
        runner.close()
        await Task.yield()
        #expect(rail.plays.isEmpty)
    }
}
