import Foundation
import Testing

@testable import MusicHub

@MainActor
struct PlayerTests {
    let rail = FakeRail()

    private func makePlayer(
        _ others: FakeRail..., retry: Duration = .seconds(30), audio: Duration = .seconds(30),
        start: Duration = .seconds(30)
    ) -> Player {
        Player(rails: [rail] + others, timing: .init(audioRetry: retry, audioLimit: audio, startLimit: start))
    }

    @Test func isPlayingOnlyOnceThePlayerNamesTheSong() async {
        let player = makePlayer()
        async let outcome = player.play(run("a", "b"), commandID: "c1")
        await eventually("asked the rail") { rail.plays.count == 1 }
        #expect(player.now.state == .loading)
        #expect(player.now.externalID.isEmpty)

        rail.say(.playing, "old song")
        #expect(player.now.state == .loading)

        rail.say(.playing, "a", index: 0)
        #expect(await outcome == CommandOutcome(.done))
        #expect(player.now.state == .playing)
        #expect(player.now.externalID == "a")
        #expect(player.now.commandID == "c1")

        rail.say(.playing, "b", index: 1)
        #expect(player.now.index == 1)
        #expect(player.now.song?.title == "Hub title b")
    }

    @Test func aNewSongReplacesTheOldOneAndItsLateNews() async {
        let player = makePlayer()
        async let first = player.play(run("a"), commandID: "c1")
        await eventually("first") { rail.plays.count == 1 }
        async let second = player.play(run("b"), commandID: "c2")
        await eventually("second") { rail.plays.count == 2 }
        #expect(await first.status == .superseded)

        rail.say(.playing, "a", play: 0)
        #expect(player.now.state == .loading)
        #expect(player.now.commandID == "c2")

        rail.say(.playing, "b")
        #expect(await second.status == .done)
        rail.say(.stopped, "a", play: 0)
        #expect(player.now.state == .playing)
    }

    @Test func oneRailStopsBeforeAnotherStarts() async {
        let files = FakeRail(.localFile)
        let player = makePlayer(files)
        async let first = player.play(run("a"), commandID: "c1")
        await eventually("first") { rail.plays.count == 1 }
        rail.say(.playing, "a")
        _ = await first

        async let second = player.play(run("f", on: .localFile), commandID: "c2")
        await eventually("second") { files.plays.count == 1 }
        #expect(rail.actions == ["stop"])
        files.say(.playing, "f")
        #expect(await second.status == .done)
        #expect(player.now.provider == .localFile)
    }

    @Test func anotherSongThanAskedForIsAFailureThatNamesIt() async {
        let player = makePlayer(start: .milliseconds(100))
        async let outcome = player.play(run("a"), commandID: "c1")
        await eventually("asked") { rail.plays.count == 1 }
        rail.say(.playing, "z")
        let queued = await player.queue(run("b", after: "c1"), commandID: "c2")
        #expect(await outcome.message.contains("“Title z”"))
        #expect(player.now.state == .failed)
        #expect(queued.status == .superseded)
        #expect(rail.appended.isEmpty)
    }

    @Test(arguments: [RailReport.State.paused, .stopped])
    func aSongThatHasStoppedIsNotNamedAsPlaying(_ state: RailReport.State) async {
        let player = makePlayer(start: .milliseconds(100))
        async let outcome = player.play(run("a"), commandID: "c1")
        await eventually("asked") { rail.plays.count == 1 }
        rail.say(.playing, "z")
        rail.say(state, "z")
        #expect(await outcome.error == HubError(.didNotStart))
    }

    @Test func aRailThatNeverStartsIsAFailure() async {
        let player = makePlayer(start: .milliseconds(50))
        let outcome = await player.play(run("a"), commandID: "c1")
        #expect(outcome.status == .failed)
        #expect(player.now.state == .failed)
        #expect(rail.actions == ["stop"])
    }

    @Test func waitsForTheSoundThenStarts() async {
        rail.errors = [HubError(.audioBusy)]
        let player = makePlayer()
        async let outcome = player.play(run("a"), commandID: "c1")
        await eventually("waiting") { player.now.state == .waitingForAudio }

        player.audioMayBeFree()
        await eventually("tried again") { rail.plays.count == 2 }
        rail.say(.playing, "a")
        #expect(await outcome.status == .done)
    }

    @Test func aCallThatComesWhileStartingMakesTheSongWait() async {
        let player = makePlayer(retry: .milliseconds(30))
        async let outcome = player.play(run("a"), commandID: "c1")
        await eventually("asked") { rail.plays.count == 1 }
        rail.say(.interrupted, "a")
        #expect(player.now.state == .waitingForAudio)
        await eventually("tried again by itself") { rail.plays.count >= 2 }
        rail.say(.playing, "a")
        #expect(await outcome.status == .done)
    }

    @Test func dropsTheSongWhenTheSoundStaysTaken() async {
        rail.errors = Array(repeating: HubError(.audioBusy), count: 1000)
        let player = makePlayer(retry: .milliseconds(20), audio: .milliseconds(150))
        let outcome = await player.play(run("a"), commandID: "c1")
        #expect(outcome.status == .expired)
        #expect(player.now.state == .stopped)
        let tries = rail.plays.count
        try? await Task.sleep(for: .milliseconds(100))
        #expect(rail.plays.count == tries)
    }

    @Test func pausingAWaitingSongDropsIt() async {
        rail.errors = [HubError(.audioBusy)]
        let player = makePlayer()
        async let outcome = player.play(run("a"), commandID: "c1")
        await eventually("waiting") { player.now.state == .waitingForAudio }
        #expect(player.control(.pause).status == .done)
        #expect(await outcome.status == .superseded)
        player.audioMayBeFree()
        try? await Task.sleep(for: .milliseconds(50))
        #expect(rail.plays.count == 1)
    }

    @Test func queuedSongsBelongToTheCommandThatBroughtThem() async {
        let player = makePlayer()
        async let first = player.play(run("a", "b"), commandID: "c1")
        await eventually("asked") { rail.plays.count == 1 }
        rail.say(.playing, "a", index: 0)
        _ = await first

        #expect(await player.queue(run("c", "a", after: "c1"), commandID: "c2").status == .done)
        #expect(await player.queue(run("d", after: "c2"), commandID: "c3").status == .done)
        #expect(rail.appended.count == 2)
        #expect(player.now.commandID == "c1")

        rail.say(.playing, "a", index: 3)
        #expect(player.now.commandID == "c2")
        #expect(player.now.index == 1)
        rail.say(.playing, "d", index: 4)
        #expect(player.now.commandID == "c3")
        #expect(player.now.index == 0)
    }

    @Test func aSongThePersonStartedBelongsToNoCommand() async {
        let player = makePlayer()
        async let first = player.play(run("a", "b"), commandID: "c1")
        await eventually("asked") { rail.plays.count == 1 }
        rail.say(.playing, "a", index: 0)
        _ = await first
        rail.say(.playing, "theirs", index: 0)
        #expect(player.now.commandID.isEmpty)
        #expect(player.now.externalID == "theirs")
        rail.say(.playing, "b", index: 1)
        #expect(player.now.commandID == "c1")
    }

    /// Uploads and radio streams report an empty external ID.
    @Test(arguments: ["theirs", ""])
    func nothingIsQueuedBehindWhatThePersonStarted(_ id: String) async {
        let player = makePlayer()
        async let first = player.play(run("a"), commandID: "c1")
        await eventually("asked") { rail.plays.count == 1 }
        rail.say(.playing, "a", index: 0)
        _ = await first
        rail.say(.playing, id)
        #expect(player.now.commandID.isEmpty)
        #expect(await player.queue(run("b", after: "c1"), commandID: "c2").status == .superseded)
        #expect(rail.appended.isEmpty)
    }

    @Test func pauseReachesAPlayerThatOutlivedTheApp() {
        let player = makePlayer()
        #expect(player.control(.pause).message == "Nothing was playing.")
        #expect(rail.actions.isEmpty)
        rail.isSounding = true
        #expect(player.control(.stop) == CommandOutcome(.done))
        #expect(rail.actions == ["pause"])
    }

    @Test func resumingDuringACallIsNotDone() async {
        let player = makePlayer()
        async let first = player.play(run("a"), commandID: "c1")
        await eventually("asked") { rail.plays.count == 1 }
        rail.say(.playing, "a", index: 0)
        _ = await first
        rail.errors = [HubError(.audioBusy)]
        #expect(player.control(.resume).error == HubError(.audioBusy))
    }

    @Test func aSongAlreadyStartingIsNotStartedAgain() async {
        rail.errors = [HubError(.audioBusy)]
        let player = makePlayer()
        async let outcome = player.play(run("a"), commandID: "c1")
        await eventually("waiting") { player.now.state == .waitingForAudio }
        player.audioMayBeFree()
        await eventually("tried again") { rail.plays.count == 2 }
        player.audioMayBeFree()
        try? await Task.sleep(for: .milliseconds(30))
        #expect(rail.plays.count == 2)
        rail.say(.playing, "a")
        #expect(await outcome.status == .done)
    }

    @Test func queueingBehindAReplacedRunIsRefused() async {
        rail.errors = [HubError(.audioBusy)]
        let player = makePlayer()
        async let first = player.play(run("a"), commandID: "c1")
        await eventually("waiting") { player.now.state == .waitingForAudio }
        async let queued = player.queue(run("b", after: "c1"), commandID: "c2")
        try? await Task.sleep(for: .milliseconds(20))
        async let third = player.play(run("x"), commandID: "c3")
        await eventually("replaced") { rail.plays.count == 2 }
        rail.say(.playing, "x")
        #expect(await first.status == .superseded)
        #expect(await queued.status == .superseded)
        #expect(await third.status == .done)
        #expect(await player.queue(run("b", after: "c1"), commandID: "c4").status == .superseded)
        #expect(rail.appended.isEmpty)
    }
}

struct StoreQueueTests {
    @Test func namesTheStartSong() {
        let queue = StoreQueue(run("a", "b", "c", start: 1))
        #expect(queue.storeIDs == ["a", "b", "c"])
        #expect(queue.startID == "b")
        #expect(queue.offset == 0)
    }

    @Test func beginsAtTheStartSongWhenItAlsoComesEarlier() {
        let queue = StoreQueue(run("a", "b", "a", "c", start: 2))
        #expect(queue.storeIDs == ["a", "c"])
        #expect(queue.offset == 2)
    }
}
