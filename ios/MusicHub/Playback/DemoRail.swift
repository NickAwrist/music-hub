#if DEBUG && targetEnvironment(simulator)
    import Foundation

    /// Use -demo with a simulator paired to a disposable hub. All catalog and playlist calls stay real.
    @MainActor
    final class DemoRail: Rail, TransportControl, Seekable {
        nonisolated static let enabled = CommandLine.arguments.contains("-demo")
        let provider = Provider.appleMusic
        var onReport: ((RailReport) -> Void)?
        private var attempt: UUID?
        private var items: [Hub_V1_PlayItem] = []
        private var index = 0
        private var prepared = false
        private var started: Date?
        private var offset = 0.0
        private var fail = CommandLine.arguments.contains("-fail")
        var isSounding: Bool { started != nil }
        private var position: Double { offset + (started.map { -$0.timeIntervalSinceNow } ?? 0) }

        func play(_ run: PlayRun, attempt: UUID) async throws {
            stop()
            self.attempt = attempt
            items = run.items
            index = Int(run.startIndex)
            try await Task.sleep(for: .seconds(CommandLine.arguments.contains("-slow") ? 8 : 1))
            guard self.attempt == attempt else { throw CancellationError() }
            if fail {
                fail = false
                throw HubError(.didNotStart)
            }
            prepared = true
            offset = min(38, Double(items[index].song.durationMs) / 3000)
            beginPlayback()
        }

        func append(_ run: PlayRun) async throws { items += run.items }
        func stop() {
            prepared = false
            attempt = nil
            started = nil
            items = []
            offset = 0
        }
        func pause() {
            offset = position
            started = nil
            refresh()
        }
        func resume() throws {
            if CommandLine.arguments.contains("-fail-resume") { throw HubError(.audioBusy) }
            beginPlayback()
        }
        private func beginPlayback() {
            started = .now
            refresh()
        }
        func seek(to seconds: TimeInterval) {
            offset = seconds
            if isSounding { started = .now }
            refresh()
        }
        func previous() {
            index = max(0, index - 1)
            seek(to: 0)
        }
        func next() {
            if index + 1 < items.count {
                index += 1
                seek(to: 0)
            } else if let attempt {
                stop()
                onReport?(RailReport(attempt: attempt, state: .stopped))
            }
        }

        func refresh() {
            guard let attempt, items.indices.contains(index), prepared else { return }
            let item = items[index]
            let title =
                CommandLine.arguments.contains("-long")
                ? "Violin Concerto in D Major, Op. 35: I. Allegro moderato – Moderato assai" : item.song.title
            if item.song.durationMs > 0, position * 1000 >= Double(item.song.durationMs) { return next() }
            onReport?(
                RailReport(
                    attempt: attempt, state: isSounding ? .playing : .paused,
                    externalID: item.source.externalID, title: title, artist: item.song.artist,
                    index: index, position: position))
        }
    }
#endif
