import AVFAudio
import Foundation
import Testing

@testable import MusicHub

@MainActor
private final class FakeSilence: Silence, ExtraTime {
    var isPlaying = false
    var refusal: HubError?
    private(set) var starts = 0
    private(set) var hasExtraTime = false

    func start() throws(HubError) {
        starts += 1
        if let refusal { throw refusal }
        isPlaying = true
    }
    func stop() { isPlaying = false }
    func begin() { hasExtraTime = true }
    func end() { hasExtraTime = false }
}

@MainActor
struct StayReadyTests {
    private let silence = FakeSilence()
    private let log = ConnectionLog(file: nil)

    private func make(check: Duration = .seconds(60), asleepAfter: Duration = .seconds(60)) -> StayReady {
        StayReady(silence: silence, log: log, extraTime: silence, timing: .init(check: check, asleepAfter: asleepAfter))
    }

    @Test func playsOnlyWhileWanted() {
        let stay = make()
        stay.check(because: "test")
        stay.mediaServicesWereReset()
        #expect(silence.starts == 0)
        stay.set(wanted: true)
        #expect(stay.state == .on)
        stay.set(wanted: true)
        #expect(silence.starts == 1)
        stay.set(wanted: false)
        #expect(stay.state == .off)
        #expect(!silence.isPlaying)
    }

    @Test func comesBackAfterACall() {
        let stay = make()
        stay.set(wanted: true)
        silence.isPlaying = false
        silence.refusal = HubError(.audioBusy)
        stay.interrupted(by: "A call.")
        #expect(stay.state == .lost(because: "A call."))
        #expect(silence.hasExtraTime)
        stay.check(because: "still ringing")
        #expect(stay.state == .lost(because: "A call."))
        silence.refusal = nil
        stay.check(because: "the interruption ended")
        #expect(stay.state == .on)
        #expect(!silence.hasExtraTime)
    }

    /// iOS does not always post an interruption-ended notification.
    @Test func comesBackWithoutBeingTold() async {
        let stay = make(check: .milliseconds(20))
        stay.set(wanted: true)
        silence.isPlaying = false
        await eventually("started again") { silence.isPlaying }
        #expect(stay.state == .on)
    }

    @Test func aResetOfTheMediaServicesNeedsANewStart() {
        let stay = make()
        stay.set(wanted: true)
        stay.mediaServicesWereReset()
        #expect(silence.starts == 2)
    }

    @Test func noticesThatTheAppWasStopped() async {
        let stay = make(asleepAfter: .milliseconds(30))
        var wakes = 0
        stay.onWake = { wakes += 1 }
        stay.check(because: "test")
        #expect(stay.lastSleep == nil)
        try? await Task.sleep(for: .milliseconds(60))
        stay.check(because: "test")
        #expect(wakes == 1)
        #expect(stay.lastSleep != nil)
        #expect(log.entries.last?.text.hasPrefix("Awake again") == true)
    }

    @Test func saysWhetherASongWouldPlay() {
        #expect(Readiness(link: .connected, stay: .on, player: .stopped) == .ready)
        #expect(Readiness(link: .connected, stay: .on, player: .playing) == .playing)
        #expect(Readiness(link: .connected, stay: .lost(because: "A call."), player: .paused) == .readyWhileOpen(because: "A call."))
        #expect(Readiness(link: .connected, stay: .off, player: .stopped) == .readyWhileOpen(because: "Play When Locked is off."))
        for link in [HubLink.Status.waiting, .connecting, .off] {
            guard case .asleep = Readiness(link: link, stay: .on, player: .playing) else {
                Issue.record("not asleep while \(link)")
                continue
            }
        }
    }

    @Test func theSilenceIsAValidFileOfZeros() throws {
        let player = try AVAudioPlayer(data: LoopedSilence.wave)
        #expect(player.duration == 10)
        #expect(LoopedSilence.wave.dropFirst(44).allSatisfy { $0 == 0 })
    }
}

@Test func connectionDistinguishesLockedPlaybackFromAnOpenConnection() {
    #expect(StayReady.State.on.connectionLabel(connected: true) == "Connected")
    #expect(StayReady.State.off.connectionLabel(connected: true) == "Connected · Only while open")
    let lost = StayReady.State.lost(because: "Call")
    #expect(lost.connectionLabel(connected: true) == "Connected · Only while open")
    #expect(lost.connectionLabel(connected: false) == "Offline")
}
