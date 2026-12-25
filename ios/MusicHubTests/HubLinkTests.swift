import Foundation
import Testing

@testable import MusicHub

@MainActor
struct HubLinkTests {
    let connection = FakeConnection()

    private func start(
        silence: Duration = .seconds(30), backoff: Backoff = Backoff(first: .milliseconds(10)),
        onPairAgain: @escaping (String) -> Void = { _ in }
    ) -> HubLink {
        let log = ConnectionLog(file: nil)
        let link = HubLink(
            connection: connection, rails: [.appleMusic], log: log,
            errors: ErrorHandler(log: log, onPairAgain: onPairAgain),
            timing: .init(silence: silence, backoff: backoff))
        link.start()
        return link
    }

    @Test func backoffGrowsToFifteenSeconds() {
        var backoff = Backoff()
        let waits = (0..<7).map { _ in backoff.next() }
        #expect(waits == [.milliseconds(500), .seconds(1), .seconds(2), .seconds(4), .seconds(8), .seconds(15), .seconds(15)])
        backoff.reset()
        #expect(backoff.next() == .milliseconds(500))
    }

    @Test func opensAgainWhenTheLineCloses() async {
        let link = start()
        await eventually("open") { connection.opened == 1 }
        connection.say(.heartbeat)
        await eventually("connected") { link.status == .connected }
        connection.close(HubError(.hubUnreachable))
        await eventually("opened again") { connection.opened == 2 }
        #expect(link.status != .connected)
    }

    @Test func silenceCountsAsGone() async {
        let link = start(silence: .milliseconds(150))
        await eventually("open") { connection.opened == 1 }
        connection.say(.heartbeat)
        await eventually("opened again") { connection.opened >= 2 }
        link.stop()
    }

    @Test func aNetworkChangeSkipsTheWait() async {
        let link = start(backoff: Backoff(first: .seconds(60)))
        await eventually("open") { connection.opened == 1 }
        connection.close()
        await eventually("waiting") { link.status == .waiting }
        link.reconnect(because: "test")
        await eventually("opened again") { connection.opened == 2 }
        // Verify `reconnect` also replaces a live stream.
        connection.say(.heartbeat)
        await eventually("connected") { link.status == .connected }
        link.reconnect(because: "test")
        await eventually("opened once more") { connection.opened == 3 }
    }

    @Test func comingToTheFrontLeavesAFreshLineAlone() async {
        let link = start(backoff: Backoff(first: .seconds(60)))
        await eventually("open") { connection.opened == 1 }
        link.reconnectIfStale(because: "test")
        connection.say(.heartbeat)
        await eventually("connected") { link.status == .connected }
        link.reconnectIfStale(because: "test")
        #expect(connection.opened == 1)
        connection.close()
        await eventually("waiting") { link.status == .waiting }
        link.reconnectIfStale(because: "test")
        await eventually("opened again") { connection.opened == 2 }
    }

    @Test func aCommandOnAnAbandonedLineIsNotCarriedOut() async {
        let link = start()
        var commands: [String] = []
        link.onCommand = { commands.append($0.id) }
        await eventually("open") { connection.opened == 1 }
        link.reconnect(because: "test")
        await eventually("opened again") { connection.opened == 2 }
        connection.say(.command(.with { $0.id = "old" }), line: 0)
        connection.say(.command(.with { $0.id = "new" }), line: 1)
        await eventually("got one") { !commands.isEmpty }
        #expect(commands == ["new"])
    }

    @Test func aRejectedKeyEndsTheLink() async {
        var isRejected = false
        let link = start { _ in isRejected = true }
        await eventually("open") { connection.opened == 1 }
        connection.close(HubError(.unauthenticated))
        await eventually("told") { isRejected }
        #expect(link.status == .off)
        try? await Task.sleep(for: .milliseconds(50))
        #expect(connection.opened == 1)
    }
}
