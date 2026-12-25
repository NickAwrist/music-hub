import Foundation
import Testing

@testable import MusicHub

@MainActor
struct PlaybackTests {
    let rail = FakeRail()

    @Test func failedRequestKeepsTheSongAndOffersRetry() async {
        let playback = Playback(player: Player(rails: [rail]), errors: ErrorHandler(log: ConnectionLog(file: nil)))
        let song = Song.with { $0.id = "a" }
        playback.start(song) { () throws(HubError) in throw HubError(.didNotStart) }
        #expect(playback.presented)
        #expect(playback.now.state == .loading)
        await eventually("error shown") { playback.now.state == .failed }
        #expect(playback.now.song == song)
        #expect(!playback.now.message.isEmpty)
    }

    @Test func reportReplacesTheRequestAndLateErrorCannotUndoIt() async {
        let player = Player(rails: [rail])
        let playback = Playback(player: player, errors: ErrorHandler(log: ConnectionLog(file: nil)))
        player.onChange = playback.reported
        playback.start(Song()) { () throws(HubError) in
            await eventually("rail playing") { player.now.state == .playing }
            throw HubError(.didNotStart)
        }
        async let result = player.play(run("a"), commandID: "1")
        await eventually("started") { !rail.plays.isEmpty }
        rail.say(.playing, "a")
        _ = await result
        #expect(playback.now.state == .playing)
    }

    @Test func seekSurvivesAnOldSampleAndCannotMoveTheNextTrack() async {
        let player = Player(rails: [rail])
        var queue = run("a", "b")
        queue.items[0].song.durationMs = 120000
        queue.items[1].song.durationMs = 120000
        async let result = player.play(queue, commandID: "1")
        await eventually("started") { !rail.plays.isEmpty }
        rail.say(.playing, "a")
        _ = await result
        let original = player.now
        player.seek(32, for: original)
        rail.say(.playing, "a")
        #expect(player.now.position >= 32)
        rail.say(.playing, "b")
        player.seek(90, for: original)
        #expect(player.now.position == 0)
        #expect(rail.actions == ["seek 32.0"])
    }
}

extension PlaybackTests {
    @Test func sentWithoutLocalPlaybackDoesNotSpinForever() async {
        let playback = Playback(
            player: Player(rails: [rail]), errors: ErrorHandler(log: ConnectionLog(file: nil)),
            confirmationLimit: .milliseconds(10))
        playback.start(Song()) {}
        await eventually("unconfirmed playback") { playback.now.state == .failed }
    }
}

extension PlaybackTests {
    private func connected() -> (Player, Playback) {
        let player = Player(rails: [rail])
        let playback = Playback(player: player, errors: ErrorHandler(log: ConnectionLog(file: nil)))
        player.onChange = playback.reported
        return (player, playback)
    }

    @Test func dismissingFailureRestoresThePreviousPlayer() async {
        let (player, playback) = connected()
        async let outcome = player.play(run("a"), commandID: "first")
        await eventually("asked") { !rail.plays.isEmpty }
        rail.say(.playing, "a")
        _ = await outcome
        playback.start(Song()) { () throws(HubError) in throw HubError(.didNotStart) }
        await eventually("failed") { playback.now.state == .failed }
        playback.presented = false
        #expect(playback.now.externalID == "a")
        #expect(playback.now.state == .playing)
    }

    @Test func newerReportReplacesAnOpenFailure() async {
        let (player, playback) = connected()
        async let outcome = player.play(run("a", "b"), commandID: "first")
        await eventually("asked") { !rail.plays.isEmpty }
        rail.say(.playing, "a")
        _ = await outcome
        playback.start(Song()) { () throws(HubError) in throw HubError(.didNotStart) }
        await eventually("failed") { playback.now.state == .failed }
        rail.say(.playing, "b")
        #expect(playback.now.externalID == "b")
    }

    @Test(arguments: [true, false])
    func lateReplyCannotReplaceANewerTap(fails: Bool) async {
        let (_, playback) = connected()
        var reply: CheckedContinuation<Void, Never>?
        var finished = false
        playback.start(.with { $0.id = "a" }) { () throws(HubError) in
            await withCheckedContinuation { reply = $0 }
            finished = true
            if fails { throw HubError(.didNotStart) }
        }
        await eventually("sent A") { reply != nil }
        playback.start(.with { $0.id = "b" }) {}
        reply?.resume()
        await eventually("A returned") { finished }
        #expect(playback.now.song?.id == "b")
        #expect(playback.now.state == .loading)
        playback.close()
    }

    @Test(arguments: [TransportAction.pause, .stop, .next, .previous])
    func transportClearsAnUnconfirmedTap(_ action: TransportAction) {
        let (player, playback) = connected()
        playback.start(Song()) {}
        player.refresh()
        #expect(playback.now.starting)
        _ = player.control(action)
        #expect(playback.now.state == .stopped)
    }

    @Test(arguments: [TransportAction.pause, .stop, .next, .previous])
    func transportSettlesAnUnstartedCommand(_ action: TransportAction) async {
        let (player, playback) = connected()
        async let outcome = player.play(run("a"), commandID: "one")
        await eventually("asked") { !rail.plays.isEmpty }
        _ = player.control(action)
        #expect(await outcome.status == .superseded)
        rail.say(.playing, "a")
        #expect(playback.now.state == .stopped)
    }

    @Test(arguments: [true, false])
    func remoteCommandWinsOverLocalTap(failed: Bool) async {
        let (player, playback) = connected()
        playback.start(.with { $0.id = "tap" }) { () throws(HubError) in
            if failed { throw HubError(.didNotStart) }
        }
        if failed { await eventually("failed") { playback.now.state == .failed } }
        async let outcome = player.play(run("remote"), commandID: "command")
        await eventually("asked") { !rail.plays.isEmpty }
        #expect(playback.now.commandID == "command")
        rail.say(.playing, "remote")
        _ = await outcome
        #expect(playback.now.externalID == "remote")
        #expect(playback.now.state == .playing)
    }

    @Test(arguments: [TransportAction.pause, .previous, .next])
    func transportResetsSeekProtection(_ action: TransportAction) async {
        let (player, playback) = connected()
        var queue = run("a")
        queue.items[0].song.durationMs = 120000
        async let outcome = player.play(queue, commandID: "one")
        await eventually("asked") { !rail.plays.isEmpty }
        rail.say(.playing, "a")
        _ = await outcome
        playback.seek(40, for: playback.now)
        playback.control(action)
        rail.say(.playing, "a")
        #expect(playback.now.position == 0)
    }

    @Test(arguments: [true, false])
    func seekCannotCrossAStateOrQueueIndexChange(paused: Bool) async {
        let (player, playback) = connected()
        var queue = run("a", "a")
        queue.items[0].song.durationMs = 120000
        async let outcome = player.play(queue, commandID: "one")
        await eventually("asked") { !rail.plays.isEmpty }
        rail.say(.playing, "a", index: 0)
        _ = await outcome
        let track = playback.now
        playback.seek(40, for: track)
        rail.say(paused ? .paused : .playing, "a", index: paused ? 0 : 1)
        playback.seek(80, for: track)
        #expect(playback.now.position == 0)
    }

    @Test func sheetWaitsForDismissalEvenIfTheRequestFailsImmediately() async {
        let (_, playback) = connected()
        playback.start(Song(), afterSheet: true) { () throws(HubError) in throw HubError(.didNotStart) }
        await eventually("failed") { playback.now.state == .failed }
        #expect(!playback.presented)
        playback.sheetDismissed()
        #expect(playback.presented)
        playback.presented = false
        playback.sheetDismissed()
        #expect(!playback.presented)
    }

    @Test func miniErrorsArePresentedOnlyWhereTheyOccurred() {
        let (_, playback) = connected()
        playback.control(.resume)
        #expect(playback.miniError != nil)
        #expect(playback.controlError == nil)
        playback.presented = true
        #expect(playback.miniError == nil)
        playback.control(.next)
        #expect(playback.controlError != nil)
        playback.presented = false
        #expect(playback.controlError == nil)
    }

    @Test func closingCancelsTheRequestWithoutPublishingItsFailure() async {
        let (_, playback) = connected()
        var started = false
        var canceled = false
        playback.start(Song()) { () throws(HubError) in
            started = true
            try? await Task.sleep(for: .seconds(30))
            canceled = Task.isCancelled
            throw HubError(.didNotStart)
        }
        await eventually("sent") { started }
        playback.close()
        await eventually("canceled") { canceled }
        #expect(!playback.presented)
        #expect(playback.now.state == .stopped)
    }
}

extension PlaybackTests {
    @Test(arguments: [RailReport.State.paused, .stopped])
    func actualTransportReportClearsALoadingTap(_ state: RailReport.State) async {
        let (player, playback) = connected()
        async let result = player.play(run("a"), commandID: "one")
        await eventually("asked") { !rail.plays.isEmpty }
        rail.say(.playing, "a")
        _ = await result
        playback.start(.with { $0.id = "b" }) {}
        rail.say(.playing, "a")
        #expect(playback.now.state == .loading)
        rail.say(state, "a")
        #expect(playback.now.state == (state == .paused ? .paused : .stopped))
    }

    @Test func dismissingRailFailureClearsTheFailedTrack() async {
        let (player, playback) = connected()
        playback.presented = true
        rail.errors = [HubError(.didNotStart)]
        _ = await player.play(run("a"), commandID: "one")
        #expect(playback.now.state == .failed)
        playback.presented = false
        #expect(playback.now.state == .stopped)
        #expect(playback.now.song == nil)
    }
}
