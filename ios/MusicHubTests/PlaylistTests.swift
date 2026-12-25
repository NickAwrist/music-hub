import Foundation
import Testing

@testable import MusicHub

@MainActor
struct PlaylistTests {
    private let errors = ErrorHandler(log: ConnectionLog(
        file: URL.temporaryDirectory.appending(path: "log-\(UUID().uuidString).json")))

    private func opened(_ playlists: Playlist...) async -> (hub: FakeHub, store: PlaylistStore) {
        let hub = FakeHub(playlists)
        let store = PlaylistStore(hub: hub, errors: errors)
        await store.refresh()
        return (hub, store)
    }

    private func songs(_ store: PlaylistStore, _ id: String = "Focus") -> [String]? {
        store.playlist(id)?.entries.map(\.id)
    }

    // MARK: - Loading

    @Test func aFailedLoadIsShownWithAndWithoutEarlierPlaylists() async {
        let hub = FakeHub([playlist("Focus")])
        let store = PlaylistStore(hub: hub, errors: errors)
        hub.errors = [HubError(.hubUnreachable)]
        await store.refresh()
        #expect(store.playlists == nil)
        #expect(store.problem != nil)

        await store.refresh()
        #expect(store.playlists?.count == 1)
        #expect(store.problem == nil)

        hub.errors = [HubError(.hubUnreachable)]
        await store.refresh()
        #expect(store.playlists?.count == 1)
        #expect(store.problem != nil)
    }

    @Test func aListAskedForBeforeAChangeDoesNotUndoIt() async throws {
        let (hub, store) = await opened(playlist("Focus"))
        hub.isHolding = true
        let loading = Task { await store.refresh() }
        await eventually("asked for the list") { hub.calls == ["list", "list"] }
        let creating = Task { try await store.create(named: "Evening") }
        await eventually("asked to create") { hub.calls.last == "create Evening" }
        hub.isHolding = false
        await loading.value
        _ = try await creating.value
        await eventually("loaded again") { hub.calls.last == "list" && store.playlists?.count == 2 }
    }

    // MARK: - Changing

    @Test func newAndImportedPlaylistsAppear() async throws {
        let (_, store) = await opened(playlist("Focus"))
        _ = try await store.create(named: "evening")
        #expect(store.playlist(linkedTo: "7") == nil)
        _ = try await store.importPlaylist("7")
        #expect(store.playlist(linkedTo: "7")?.name == "Imported")
        #expect(store.playlists?.map(\.name) == ["evening", "Focus", "Imported"])
    }

    @Test func movesShowAtOnceAndGoOutInOrder() async {
        let (hub, store) = await opened(playlist("Focus", "a", "b", "c"))
        let page = PlaylistPage(id: "Focus", store: store, errors: errors)
        hub.isHolding = true
        // SwiftUI `onMove` passes destination 3 (before-removal end); the server expects post-removal index 2.
        let first = Task { await page.move(from: [0], to: 3) }
        await eventually("shown at once") { songs(store) == ["b", "c", "a"] }
        let second = Task { await page.move(from: [1], to: 0) }
        await eventually("shown at once") { songs(store) == ["c", "b", "a"] }
        #expect(hub.calls == ["list", "move a 2"])
        hub.isHolding = false
        await first.value
        await second.value
        #expect(hub.calls == ["list", "move a 2", "move c 0"])
        #expect(songs(store) == ["c", "b", "a"])
        #expect(page.failure == nil)
    }

    @Test func aFailedRemovalPutsTheSongBackAndSaysWhy() async {
        let (hub, store) = await opened(playlist("Focus", "a", "b"))
        let page = PlaylistPage(id: "Focus", store: store, errors: errors)
        hub.errors = [HubError(.hubUnreachable)]
        await page.remove(at: [0])
        #expect(songs(store) == ["a", "b"])
        #expect(page.failure != nil)
    }

    @Test func playingWaitsForAMoveUnderWay() async throws {
        let (hub, store) = await opened(playlist("Focus", "a", "b"))
        hub.isHolding = true
        let moving = Task { try await store.move("a", to: 1, in: "Focus") }
        await eventually("asked to move") { hub.calls.last == "move a 1" }
        let playing = Task { try await store.play("Focus", from: "a") }
        hub.isHolding = false
        _ = try await moving.value
        try await playing.value
        #expect(hub.calls.last == "play Focus a")
    }

    // MARK: - Unsynced notices

    @Test func saysWhenTheLibraryCopyStaysAsItIs() async {
        let (_, store) = await opened(playlist("Focus", "a", "b", link: "7"), playlist("Own", "a", "b"))
        let linked = PlaylistPage(id: "Focus", store: store, errors: errors)
        await linked.remove(at: [0])
        #expect(linked.notice == "Hub only.")
        await linked.rename(to: "Work")
        #expect(linked.notice?.contains("“Copy of Focus” on Apple Music keeps its name") == true)

        let own = PlaylistPage(id: "Own", store: store, errors: errors)
        await own.remove(at: [0])
        await own.rename(to: "Mine")
        #expect(own.notice == nil)
    }

    @Test func aPullSyncsOnlyALinkedPlaylist() async {
        let (hub, store) = await opened(playlist("Focus", link: "7"), playlist("Own"))
        await PlaylistPage(id: "Own", store: store, errors: errors).refresh()
        #expect(hub.calls == ["list", "list"])
        await PlaylistPage(id: "Focus", store: store, errors: errors).refresh()
        #expect(hub.calls.suffix(2) == ["sync Focus", "list"])
    }

    // MARK: - Requests

    @Test func onlyTheLatestAnswerIsShown() async {
        let loaded = Loaded<String>(errors: errors)
        var release: CheckedContinuation<Void, Never>?
        let slow = Task {
            await loaded.load("Searching") { () throws(HubError) in
                await withCheckedContinuation { release = $0 }
                return "old"
            }
        }
        await eventually("the first one is under way") { release != nil }
        await loaded.load("Searching") { () throws(HubError) in "new" }
        release?.resume()
        await slow.value
        #expect(loaded.value == "new")
    }

    @Test func aPlayThatDidNotStartIsAFailure() {
        #expect(HubError(notPlayed: .with { $0.outcome = .playing }) == nil)
        #expect(HubError(notPlayed: .with { $0.outcome = .sent }) == nil)
        let asleep = HubError(notPlayed: .with { $0.outcome = .phoneAsleep; $0.message = "Open the app." })
        #expect(asleep?.reason == .hub(.phoneAsleep))
        #expect(asleep.flatMap { ErrorHandler.decide($0).sentence } == "Open the app.")
    }

    @Test func aSongThatWasNotAddedIsAFailure() {
        #expect(HubError(notAdded: .with { $0.entry = entry("a") }) == nil)
        #expect(HubError(notAdded: .with { $0.message = "Not found." })?.reason == .hub(.notFound))
        #expect(HubError(notAdded: .with { $0.error.reason = .searchUnavailable })?.reason == .hub(.searchUnavailable))
    }
}
