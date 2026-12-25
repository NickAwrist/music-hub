import Foundation
import Observation

/// Coordinates playback rails, allowing one active attempt at a time.
/// Events, errors, and timers are scoped to an attempt ID so stale callbacks are dropped.
@MainActor
@Observable
final class Player {
    struct Timing {
        var audioRetry = Duration.seconds(2)
        var audioLimit = Duration.seconds(60)
        var startLimit = Duration.seconds(20)
        var startCheck = Duration.seconds(1)
    }

    private(set) var now = NowPlaying()
    @ObservationIgnored var onTransport: (() -> Void)?
    @ObservationIgnored var onChange: ((NowPlaying) -> Void)?

    @ObservationIgnored private let rails: [any Rail]
    @ObservationIgnored private let timing: Timing
    @ObservationIgnored private var current: Attempt?

    init(rails: [any Rail], timing: Timing = Timing()) {
        self.rails = rails
        self.timing = timing
        for rail in rails {
            rail.onReport = { [weak self] in self?.receive($0) }
        }
    }

    var providers: [Provider] { rails.map(\.provider) }

    /// Resolves once the rail reports the requested song playing or fails.
    /// Invokes `onWaiting` when playback is delayed because another app holds audio.
    func play(
        _ run: PlayRun, commandID: String, onWaiting: @escaping () -> Void = {}
    ) async -> CommandOutcome {
        let start = Int(run.startIndex)
        guard run.items.indices.contains(start) else {
            return CommandOutcome(HubError(.nothingToPlay))
        }
        let provider = run.items[start].source.provider
        guard run.items.allSatisfy({ $0.source.provider == provider }) else {
            return CommandOutcome(HubError(.mixedSources))
        }
        guard let rail = rails.first(where: { $0.provider == provider }) else {
            return CommandOutcome(HubError(.sourceUnsupported))
        }

        let attempt = Attempt(run: run, commandID: commandID, rail: rail, onWaiting: onWaiting)
        let previous = current
        current = attempt
        previous?.settle(CommandOutcome(.superseded, "A newer song was asked for."))
        if let previous, previous.rail !== rail { previous.rail.stop() }
        publish(.loading, for: attempt)

        return await withCheckedContinuation { continuation in
            attempt.answer = continuation
            tryStart(attempt)
        }
    }

    /// Appends the next run of a playlist after the command identified by `run.afterCommandID`.
    func queue(_ run: PlayRun, commandID: String) async -> CommandOutcome {
        let replaced = CommandOutcome(.superseded, "Those songs are no longer the ones playing.")
        guard let attempt = current, attempt.songs.contains(where: { $0.commandID == run.afterCommandID }) else {
            return replaced
        }
        guard !run.items.isEmpty, run.items.allSatisfy({ $0.source.provider == attempt.rail.provider }) else {
            return CommandOutcome(HubError(.mixedSources))
        }
        guard await attempt.waitUntilStarted(), current === attempt, !attempt.isTheirs else { return replaced }
        // Record entries before appending to the rail so immediate playback reports can match them.
        let count = attempt.songs.count
        attempt.append(run, commandID: commandID)
        do {
            try await attempt.rail.append(run)
        } catch {
            attempt.songs.removeSubrange(count..<count + run.items.count)
            return CommandOutcome(error)
        }
        return current === attempt ? CommandOutcome(.done) : replaced
    }

    var upcoming: [Song] {
        guard let current, !current.isTheirs else { return [] }
        return current.songs.dropFirst(current.lastIndex + 1).map { $0.item.song }
    }

    func seek(_ seconds: Double, for track: NowPlaying) {
        guard let current, current.hasStarted, let rail = current.rail as? any Seekable,
            track.state == now.state, track.commandID == now.commandID,
            track.index == now.index, track.externalID == now.externalID,
            now.state == .playing || now.state == .paused, seconds.isFinite, now.duration > 0 else { return }
        var target = now
        target.position = min(max(seconds, 0), now.duration)
        target.observedAt = .now
        current.seekTarget = target
        update(target)
        rail.seek(to: target.position)
    }

    func control(_ action: TransportAction) -> CommandOutcome {
        if [.stop, .pause, .previous, .next].contains(action) { onTransport?() }
        guard let attempt = current else { return controlWhatSounds(action) }
        attempt.seekTarget = nil
        if action == .stop || (action == .pause && !attempt.hasStarted) {
            end(attempt, .stopped, CommandOutcome(.superseded, "Stopped before it started."))
            return CommandOutcome(.done)
        }
        guard attempt.hasStarted else {
            if action == .next || action == .previous {
                end(attempt, .stopped, CommandOutcome(.superseded, "Skipped before it started."))
            }
            return CommandOutcome(HubError(.notStartedYet))
        }
        guard let transport = attempt.rail as? any TransportControl else {
            return CommandOutcome(HubError(.noControls))
        }
        return steer(transport, action)
    }

    func dismissFailure() {
        if now.state == .failed { now = NowPlaying() }
    }

    func close() {
        let old = current
        current = nil
        old?.settle(CommandOutcome(.superseded, "Session closed."))
        if let old, !old.hasStarted { old.rail.stop() }
        now = NowPlaying()
    }

    /// Controls a rail that is already playing outside a hub attempt (for example Music after app relaunch).
    private func controlWhatSounds(_ action: TransportAction) -> CommandOutcome {
        let sounding = rails.lazy.compactMap { $0 as? any TransportControl }.first(where: \.isSounding)
        if let sounding { return steer(sounding, action == .stop ? .pause : action) }
        return action == .stop || action == .pause
            ? CommandOutcome(.done, "Nothing was playing.")
            : CommandOutcome(HubError(.nothingLoaded))
    }

    private func steer(_ transport: any TransportControl, _ action: TransportAction) -> CommandOutcome {
        switch action {
        case .pause: transport.pause()
        case .resume:
            do { try transport.resume() } catch { return CommandOutcome(error) }
        case .next: transport.next()
        case .previous: transport.previous()
        case .stop, .unspecified, .UNRECOGNIZED:
            return CommandOutcome(HubError(.unknownCommand))
        }
        return CommandOutcome(.done)
    }

    /// Retries a waiting attempt immediately after an audio interruption ends.
    func audioMayBeFree() {
        guard let attempt = current, attempt.isWaitingForAudio else { return }
        tryStart(attempt)
    }

    func refresh() {
        let before = now.observedAt
        current?.rail.refresh()
        guard now.observedAt == before else { return }
        var fresh = now
        fresh.observedAt = .now
        update(fresh)
    }

    // MARK: - Starting

    private func tryStart(_ attempt: Attempt) {
        attempt.retry?.cancel()
        attempt.retry = nil
        attempt.tries += 1
        let thisTry = attempt.tries
        attempt.startTimer?.cancel()
        attempt.startTimer = after(timing.startLimit) { [weak self] in
            self?.startTimedOut(attempt)
        }
        attempt.startTask?.cancel()
        attempt.startTask = Task {
            guard !Task.isCancelled, isPending(attempt), attempt.tries == thisTry else { return }
            do {
                try await attempt.rail.play(attempt.run, attempt: attempt.id)
                // Poll while starting because MediaPlayer notifications can be delayed or missed.
                while isPending(attempt), attempt.tries == thisTry {
                    try await Task.sleep(for: timing.startCheck)
                    if isPending(attempt), attempt.tries == thisTry { attempt.rail.refresh() }
                }
            } catch {
                guard isPending(attempt), attempt.tries == thisTry else { return }
                let outcome = CommandOutcome(error)
                switch outcome.error?.reason {
                case .hub(.canceled): break
                case .phone(.audioBusy): waitForAudio(attempt)
                default: end(attempt, .failed, outcome)
                }
            }
        }
    }

    private func waitForAudio(_ attempt: Attempt) {
        attempt.startTimer?.cancel()
        if attempt.audioTimer == nil {
            attempt.audioTimer = after(timing.audioLimit) { [weak self] in
                guard let self, isPending(attempt) else { return }
                end(attempt, .stopped, CommandOutcome(
                    .expired, ErrorHandler.audioExpired))
            }
            publish(.waitingForAudio, for: attempt)
            attempt.onWaiting()
        }
        attempt.retry?.cancel()
        attempt.retry = after(timing.audioRetry) { [weak self] in
            guard let self, isPending(attempt) else { return }
            tryStart(attempt)
        }
    }

    private func startTimedOut(_ attempt: Attempt) {
        guard isPending(attempt) else { return }
        let error = attempt.otherSong.map {
            HubError(.playsAnotherSong, detail: "“\($0.title)” (\($0.externalID))")
        }
        end(attempt, .failed, CommandOutcome(error ?? HubError(.didNotStart)))
    }

    /// Clears `current` before stopping the rail so stop-time callbacks are ignored.
    private func end(_ attempt: Attempt, _ state: PlayerState, _ outcome: CommandOutcome) {
        current = nil
        let message = state == .failed || outcome.status == .expired ? outcome.message : ""
        publish(state, for: attempt, message: message)
        attempt.rail.stop()
        attempt.settle(outcome)
    }

    private func isPending(_ attempt: Attempt) -> Bool {
        current === attempt && !attempt.hasStarted
    }

    private func after(_ delay: Duration, _ action: @escaping @MainActor () -> Void) -> Task<Void, Never> {
        Task {
            try? await Task.sleep(for: delay)
            if !Task.isCancelled { action() }
        }
    }

    // MARK: - Rail reports

    private func receive(_ report: RailReport) {
        guard let attempt = current, attempt.id == report.attempt else { return }
        if !attempt.hasStarted {
            switch report.state {
            case .playing where report.externalID == attempt.expectedID:
                attempt.hasStarted = true
                publish(report, for: attempt)
                attempt.settle(CommandOutcome(.done))
            case .playing:
                if !report.externalID.isEmpty { attempt.otherSong = report }
            case .interrupted:
                attempt.otherSong = nil
                waitForAudio(attempt)
            case .paused, .stopped:
                attempt.otherSong = nil
            }
            return
        }
        publish(report, for: attempt)
    }

    private func publish(_ report: RailReport, for attempt: Attempt) {
        let found = attempt.index(of: report)
        if let found { attempt.lastIndex = found }
        // Mark playback as external when the reported track is not in the current attempt's queue.
        // Uploads and radio have no ID, so any state but stopped counts too.
        attempt.isTheirs = found == nil && (!report.externalID.isEmpty || report.state != .stopped)
        var position = report.position
        if let target = attempt.seekTarget {
            let expected = target.elapsed(at: .now)
            if let found, target.externalID == report.externalID, target.state == PlayerState(report.state),
                target.commandID == attempt.songs[found].commandID, target.index == attempt.songs[found].index,
                Date.now.timeIntervalSince(target.observedAt) < 2, abs(position - expected) > 1 {
                position = expected
            } else {
                attempt.seekTarget = nil
            }
        }
        update(NowPlaying(
            state: PlayerState(report.state),
            commandID: attempt.isTheirs ? "" : attempt.lastSong.commandID,
            provider: attempt.rail.provider,
            index: attempt.lastSong.index,
            externalID: report.externalID,
            title: report.title,
            artist: report.artist,
            song: found.map { attempt.songs[$0].item.song },
            position: position,
            observedAt: .now))
    }

    private func publish(_ state: PlayerState, for attempt: Attempt, message: String = "") {
        update(NowPlaying(
            state: state,
            commandID: attempt.lastSong.commandID,
            provider: attempt.rail.provider,
            index: attempt.lastSong.index,
            song: attempt.lastSong.item.song,
            observedAt: .now,
            message: message))
    }

    private func update(_ new: NowPlaying) {
        now = new
        onChange?(new)
    }
}

@MainActor
private final class Attempt {
    struct QueuedSong {
        var item: Hub_V1_PlayItem
        var commandID: String
        var index: Int
    }

    let id = UUID()
    let run: PlayRun
    let rail: any Rail
    let onWaiting: () -> Void

    var answer: CheckedContinuation<CommandOutcome, Never>?
    var hasStarted = false {
        didSet { if hasStarted { tellWaiters(true) } }
    }
    var tries = 0
    var songs: [QueuedSong] = []
    var lastIndex: Int
    var seekTarget: NowPlaying?
    var otherSong: RailReport?
    var isTheirs = false

    var startTask: Task<Void, Never>?
    var startTimer: Task<Void, Never>?
    var audioTimer: Task<Void, Never>?
    var retry: Task<Void, Never>?
    private var startWaiters: [CheckedContinuation<Bool, Never>] = []

    init(run: PlayRun, commandID: String, rail: any Rail, onWaiting: @escaping () -> Void) {
        self.run = run
        self.rail = rail
        self.onWaiting = onWaiting
        lastIndex = Int(run.startIndex)
        append(run, commandID: commandID)
    }

    var lastSong: QueuedSong { songs[lastIndex] }

    func append(_ run: PlayRun, commandID: String) {
        songs += run.items.enumerated().map { QueuedSong(item: $1, commandID: commandID, index: $0) }
    }

    func waitUntilStarted() async -> Bool {
        if hasStarted { return true }
        return await withCheckedContinuation { startWaiters.append($0) }
    }

    private func tellWaiters(_ started: Bool) {
        startWaiters.forEach { $0.resume(returning: started) }
        startWaiters = []
    }

    var expectedID: String { run.items[Int(run.startIndex)].source.externalID }
    var isWaitingForAudio: Bool { retry != nil && !hasStarted }

    func settle(_ outcome: CommandOutcome) {
        startTask?.cancel()
        startTask = nil
        startTimer?.cancel()
        audioTimer?.cancel()
        retry?.cancel()
        answer?.resume(returning: outcome)
        answer = nil
        tellWaiters(hasStarted)
    }

    /// Matches a rail report to `songs` by external ID (using queue index to disambiguate duplicates),
    /// falling back to title match at the reported index when Apple Music substitutes a catalog ID.
    func index(of report: RailReport) -> Int? {
        let matches = songs.indices.filter { songs[$0].item.source.externalID == report.externalID }
        if let index = report.index, matches.contains(index) { return index }
        if let match = matches.first(where: { $0 >= lastIndex }) ?? matches.first { return match }
        guard let index = report.index, songs.indices.contains(index), !report.title.isEmpty,
            songs[index].item.song.title.caseInsensitiveCompare(report.title) == .orderedSame
        else { return nil }
        return index
    }
}

private extension PlayerState {
    init(_ state: RailReport.State) {
        switch state {
        case .playing: self = .playing
        case .paused: self = .paused
        case .stopped: self = .stopped
        case .interrupted: self = .waitingForAudio
        }
    }
}
