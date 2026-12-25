import Foundation
import Observation
import UIKit

/// Keeps the app active in the background and while locked by looping silent audio.
@MainActor
@Observable
final class StayReady {
    enum State: Equatable {
        case off
        case on
        /// Active, but audio was interrupted; iOS may suspend the app until reopened.
        case lost(because: String)
    }

    struct Sleep: Equatable {
        var from: Date
        var to: Date
    }

    struct Timing {
        var check = Duration.seconds(5)
        /// Gap longer than this between checks indicates iOS suspended the app.
        var asleepAfter = Duration.seconds(20)
    }

    private(set) var state = State.off
    private(set) var lastSleep: Sleep?
    @ObservationIgnored var onWake: (() -> Void)?

    @ObservationIgnored private let silence: any Silence
    @ObservationIgnored private let log: ConnectionLog
    @ObservationIgnored private let extraTime: any ExtraTime
    @ObservationIgnored private let timing: Timing
    @ObservationIgnored private var lastLook = (clock: ContinuousClock.now, date: Date.now)
    @ObservationIgnored private var watch: Task<Void, Never>?

    init(silence: any Silence, log: ConnectionLog, extraTime: any ExtraTime, timing: Timing = Timing()) {
        self.silence = silence
        self.log = log
        self.extraTime = extraTime
        self.timing = timing
        watch = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(for: timing.check)
                self?.look()
            }
        }
    }

    deinit { watch?.cancel() }

    /// Must be enabled while the app is foregrounded or already running in the background.
    func set(wanted: Bool) {
        if wanted, state == .off {
            start(because: "wanted")
        } else if !wanted, state != .off {
            silence.stop()
            extraTime.end()
            state = .off
            log.add("Silence stopped")
        }
    }

    func check(because sign: String) {
        noticeSleep()
        guard state != .off, !silence.isPlaying else { return }
        start(because: sign)
    }

    func interrupted(by what: String) {
        guard state == .on else { return }
        log.add("Silence interrupted: \(what)")
        lose(what)
    }

    /// Media services reset invalidates existing players, so recreate the silence loop.
    func mediaServicesWereReset() {
        guard state != .off else { return }
        start(because: "the media services restarted")
    }

    // MARK: -

    private func look() {
        noticeSleep()
        guard state != .off else { return }
        if !silence.isPlaying { start(because: "it had stopped") }
    }

    private func start(because reason: String) {
        do throws(HubError) {
            try silence.start()
            state = .on
            extraTime.end()
            log.add("Silence started: \(reason)")
        } catch {
            guard state == .off || state == .on else { return }
            let reason = ErrorHandler(log: log).handle(error, during: "Silence lost").sentence
            lose(reason ?? "")
        }
    }

    private func lose(_ reason: String) {
        // Keep the initial cause; subsequent retries typically fail with a generic error.
        guard state == .off || state == .on else { return }
        state = .lost(because: reason)
        // Request background execution time to retry restarting silence before suspension.
        extraTime.begin()
    }

    private func noticeSleep() {
        let now = (clock: ContinuousClock.now, date: Date.now)
        defer { lastLook = now }
        guard now.clock - lastLook.clock > timing.asleepAfter else { return }
        lastSleep = Sleep(from: lastLook.date, to: now.date)
        log.add("Awake again: iOS had stopped the app for \((now.clock - lastLook.clock).components.seconds) s")
        onWake?()
    }
}

@MainActor
protocol ExtraTime: AnyObject {
    func begin()
    func end()
}

@MainActor
final class BackgroundTime: ExtraTime {
    private var task = UIBackgroundTaskIdentifier.invalid

    func begin() {
        guard task == .invalid else { return }
        task = UIApplication.shared.beginBackgroundTask(withName: "Getting the silence back") { [weak self] in
            MainActor.assumeIsolated { self?.end() }
        }
    }

    func end() {
        guard task != .invalid else { return }
        UIApplication.shared.endBackgroundTask(task)
        task = .invalid
    }
}
