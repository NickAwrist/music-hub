import Foundation
import Observation

/// Manages the cached list of hub playlists and serializes optimistic mutations.
@MainActor
@Observable
final class PlaylistStore {
    /// Nil until the initial load succeeds. Optimistic removals and moves apply immediately.
    private(set) var playlists: [Playlist]?
    private(set) var problem: String?

    /// Last server-confirmed playlist list without pending optimistic edits.
    @ObservationIgnored private var confirmed: [Playlist]?
    @ObservationIgnored private var latestLoad: UUID?
    /// Mutation counter used to discard stale refresh responses.
    @ObservationIgnored private var changes = 0
    @ObservationIgnored private var changing = 0
    @ObservationIgnored private var editing = 0
    @ObservationIgnored private var needsLoad = false
    @ObservationIgnored private var lastEdit: Task<Void, Never>?
    private let hub: any HubMusic
    private let errors: ErrorHandler

    init(hub: any HubMusic, errors: ErrorHandler) {
        self.hub = hub
        self.errors = errors
    }

    func playlist(_ id: String) -> Playlist? {
        playlists?.first { $0.id == id }
    }

    func playlist(linkedTo externalID: String) -> Playlist? {
        playlists?.first { $0.hasLink && $0.link.externalID == externalID }
    }

    /// Runs in an unstructured Task so view dismissal does not cancel a shared refresh.
    func refresh() async {
        await Task { await load() }.value
    }

    private func load() async {
        let load = UUID()
        latestLoad = load
        let changesBefore = changes
        do throws(HubError) {
            let answer = try await hub.playlists()
            guard latestLoad == load else { return }
            problem = nil
            if changing > 0 {
                needsLoad = true
            } else if changes != changesBefore {
                await self.load()
            } else {
                confirmed = answer
                playlists = answer
            }
        } catch {
            let sentence = errors.handle(error, during: "Loading playlists").sentence
            if latestLoad == load, let sentence { problem = sentence }
        }
    }

    // MARK: - Changes

    func create(named name: String) async throws(HubError) -> Playlist {
        try await change { hub throws(HubError) in
            try await hub.createPlaylist(named: name)
        } apply: { insert($0) }
    }

    func importPlaylist(_ externalID: String) async throws(HubError) -> Playlist {
        try await change { hub throws(HubError) in
            try await hub.importPlaylist(externalID)
        } apply: { insert($0) }
    }

    func setCover(_ choice: CoverChoice, for id: String, client: HubClient) async throws(HubError) {
        _ = try await change { _ throws(HubError) in try await client.changeCover(choice, for: id) } apply: { replace($0) }
    }

    func rename(_ id: String, to name: String) async throws(HubError) {
        _ = try await change { hub throws(HubError) in
            try await hub.renamePlaylist(id, to: name)
        } apply: { replace($0) }
    }

    func delete(_ id: String) async throws(HubError) {
        try await change { hub throws(HubError) in
            try await hub.deletePlaylist(id)
        } apply: { confirmed?.removeAll { $0.id == id } }
    }

    func add(_ song: Song, to id: String) async throws(HubError) {
        _ = try await change { hub throws(HubError) in
            try await hub.addSong(song.id, to: id)
        } apply: { replace($0) }
    }

    func sync(_ id: String) async throws(HubError) -> String {
        try await change { hub throws(HubError) in
            try await hub.syncPlaylist(id)
        } apply: { replace($0.playlist) }.message
    }

    func remove(_ entryID: String, from id: String) async throws(HubError) -> String {
        try await edit(id) { entries in
            entries.removeAll { $0.id == entryID }
        } send: { hub throws(HubError) in
            try await hub.removeEntry(entryID, from: id)
        }
    }

    /// `index` is the place in the finished list, counted from 0.
    func move(_ entryID: String, to index: Int, in id: String) async throws(HubError) -> String {
        try await edit(id) { entries in
            guard let from = entries.firstIndex(where: { $0.id == entryID }) else { return }
            entries.insert(entries.remove(at: from), at: index)
        } send: { hub throws(HubError) in
            try await hub.moveEntry(entryID, to: index, in: id)
        }
    }

    // MARK: - Playing

    /// Waits for pending edits so playback starts with the visible order.
    func play(_ id: String, from entryID: String?) async throws(HubError) {
        await lastEdit?.value
        guard !Task.isCancelled else { throw HubError(.canceled) }
        try await hub.play(playlist: id, from: entryID)
    }

    // MARK: -

    /// Applies an optimistic edit immediately and queues its RPC behind prior edits.
    private func edit(
        _ id: String, show: (inout [PlaylistEntry]) -> Void,
        send: @escaping @Sendable (any HubMusic) async throws(HubError) -> PlaylistChange
    ) async throws(HubError) -> String {
        if let index = playlists?.firstIndex(where: { $0.id == id }) {
            show(&playlists![index].entries)
        }
        editing += 1
        let before = lastEdit
        let task = Task { () -> Result<PlaylistChange, HubError> in
            await before?.value
            do throws(HubError) {
                return .success(try await change(send, whenDone: { editing -= 1 }) { replace($0.playlist) })
            } catch {
                return .failure(error)
            }
        }
        lastEdit = Task { _ = await task.value }
        return try await task.value.get().message
    }

    private func change<Answer: Sendable>(
        _ send: @Sendable (any HubMusic) async throws(HubError) -> Answer,
        whenDone: () -> Void = {}, apply: (Answer) -> Void
    ) async throws(HubError) -> Answer {
        changes += 1
        changing += 1
        defer {
            changing -= 1
            whenDone()
            if editing == 0 { playlists = confirmed }
            if changing == 0, needsLoad {
                needsLoad = false
                Task { await refresh() }
            }
        }
        do throws(HubError) {
            let answer = try await send(hub)
            if confirmed == nil { needsLoad = true }
            apply(answer)
            return answer
        } catch {
            // Re-fetch because the server may have applied the mutation before the error.
            needsLoad = true
            throw error
        }
    }

    private func insert(_ playlist: Playlist) {
        confirmed?.append(playlist)
        confirmed?.sort { $0.name.localizedCaseInsensitiveCompare($1.name) == .orderedAscending }
    }

    /// Ignores stale responses overtaken by a higher revision.
    private func replace(_ playlist: Playlist) {
        guard let index = confirmed?.firstIndex(where: { $0.id == playlist.id }),
            confirmed![index].revision <= playlist.revision
        else { return }
        confirmed![index] = playlist
    }
}
