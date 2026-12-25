import Foundation
import Testing

@testable import MusicHub

/// Test `Rail` stub driven manually via `say(_:_:index:play:)`.
@MainActor
final class FakeRail: Rail, TransportControl, Seekable {
    let provider: Provider
    var onReport: ((RailReport) -> Void)?

    /// Errors popped and thrown by successive `play` or `resume` calls.
    var errors: [HubError] = []
    private(set) var plays: [(run: PlayRun, attempt: UUID)] = []
    private(set) var appended: [PlayRun] = []
    private(set) var actions: [String] = []

    init(_ provider: Provider = .appleMusic) { self.provider = provider }

    func play(_ run: PlayRun, attempt: UUID) async throws {
        plays.append((run, attempt))
        if !errors.isEmpty { throw errors.removeFirst() }
    }

    func append(_ run: PlayRun) async throws { appended.append(run) }
    func refresh() {}
    func stop() { actions.append("stop") }
    func pause() { actions.append("pause") }
    var isSounding = false
    func resume() throws {
        if !errors.isEmpty { throw errors.removeFirst() }
        actions.append("resume")
    }
    func seek(to seconds: TimeInterval) { actions.append("seek \(seconds)") }
    func next() { actions.append("next") }
    func previous() { actions.append("previous") }

    /// Emits a `RailReport` for the given play index, defaulting to the latest play.
    func say(_ state: RailReport.State, _ id: String, index: Int? = nil, play: Int? = nil) {
        let attempt = plays[play ?? plays.count - 1].attempt
        onReport?(RailReport(attempt: attempt, state: state, externalID: id, title: "Title \(id)", index: index))
    }
}

final class FakeConnection: HubConnection, @unchecked Sendable {
    private let lock = NSLock()
    private var lines: [AsyncThrowingStream<HubEvent, any Error>.Continuation] = []
    private var sentResults: [ResultReport] = []
    private var sentPlayback: [PlaybackReport] = []
    private var down = false
    private var refusal: HubError?
    private var refused = 0

    var opened: Int { lock.withLock { lines.count } }
    var results: [ResultReport] { lock.withLock { sentResults } }
    var playback: [PlaybackReport] { lock.withLock { sentPlayback } }
    var isDown: Bool {
        get { lock.withLock { down } }
        set { lock.withLock { down = newValue } }
    }

    /// Thrown for every result while set.
    var refusesResults: HubError? {
        get { lock.withLock { refusal } }
        set { lock.withLock { refusal = newValue } }
    }
    var refusals: Int { lock.withLock { refused } }

    func events(rails: [Provider]) -> AsyncThrowingStream<HubEvent, any Error> {
        AsyncThrowingStream { continuation in lock.withLock { lines.append(continuation) } }
    }

    func say(_ event: HubEvent, line: Int? = nil) {
        _ = lock.withLock { lines[line ?? lines.count - 1] }.yield(event)
    }

    func close(_ error: HubError? = nil) {
        lock.withLock { lines[lines.count - 1] }.finish(throwing: error)
    }

    func send(_ result: ResultReport) async throws(HubError) {
        if isDown { throw HubError(.hubUnreachable, isRetryable: true) }
        if let error = refusesResults {
            lock.withLock { refused += 1 }
            throw error
        }
        lock.withLock { sentResults.append(result) }
    }

    func send(_ playback: PlaybackReport) async throws(HubError) {
        if isDown { throw HubError(.hubUnreachable, isRetryable: true) }
        lock.withLock { sentPlayback.append(playback) }
    }
}

struct FakeLibrary: LibraryPlaylists {
    func allTracks() async throws -> [LibraryTrack] { [] }
    func tracks(_ externalID: String) async throws -> [LibraryTrack] { [] }
    let provider = Provider.appleMusic
    func list() async throws -> [LibraryPlaylist] { [.with { $0.externalID = "1"; $0.name = "Road" }] }
    func read(_ externalID: String) async throws -> LibraryPlaylistContents {
        throw HubError(.notInLibrary)
    }
    func create(name: String, catalogIDs: [String]) async throws -> LibraryChange {
        LibraryChange(contents: .init())
    }
    func add(_ catalogIDs: [String], to externalID: String) async throws -> LibraryChange {
        LibraryChange(contents: .init())
    }
}

func run(_ ids: String..., start: Int32 = 0, after: String = "", on provider: Provider = .appleMusic) -> PlayRun {
    .with {
        $0.items = ids.map { id in
            .with {
                $0.song.title = "Hub title \(id)"
                $0.source.externalID = id
                $0.source.provider = provider
            }
        }
        $0.startIndex = start
        $0.afterCommandID = after
    }
}

/// Polls until `condition` returns true or `limit` elapses, recording an issue on timeout.
@MainActor
func eventually(
    _ what: Comment, within limit: Duration = .seconds(5), sourceLocation: SourceLocation = #_sourceLocation,
    _ condition: () -> Bool
) async {
    let end = ContinuousClock.now + limit
    while !condition() {
        guard ContinuousClock.now < end else {
            Issue.record(what, sourceLocation: sourceLocation)
            return
        }
        try? await Task.sleep(for: .milliseconds(5))
    }
}
