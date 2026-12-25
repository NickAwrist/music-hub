import Foundation

@testable import MusicHub

/// In-memory `HubMusic` fake with queued errors and holdable responses.
@MainActor
final class FakeHub: HubMusic {
    var stored: [Playlist]
    /// Errors popped and thrown by successive calls.
    var errors: [HubError] = []
    /// When true, mutations run immediately and responses wait until cleared.
    var isHolding = false
    private(set) var calls: [String] = []

    init(_ playlists: [Playlist] = []) { stored = playlists }

    private func answer<Value>(_ call: String, _ work: () throws(HubError) -> Value) async throws(HubError) -> Value {
        calls.append(call)
        if !errors.isEmpty { throw errors.removeFirst() }
        let value = try work()
        while isHolding { try? await Task.sleep(for: .milliseconds(2)) }
        return value
    }

    private func change(_ id: String, _ alter: (inout Playlist) -> Void) throws(HubError) -> Playlist {
        guard let index = stored.firstIndex(where: { $0.id == id }) else { throw HubError(.notFound) }
        alter(&stored[index])
        stored[index].revision += 1
        return stored[index]
    }

    func playlists() async throws(HubError) -> [Playlist] {
        try await answer("list") { stored }
    }
    func createPlaylist(named name: String) async throws(HubError) -> Playlist {
        try await answer("create \(name)") {
            stored.append(playlist(name))
            return stored.last!
        }
    }
    func renamePlaylist(_ id: String, to name: String) async throws(HubError) -> Playlist {
        try await answer("rename \(name)") { () throws(HubError) in try change(id) { $0.name = name } }
    }
    func deletePlaylist(_ id: String) async throws(HubError) {
        try await answer("delete \(id)") { stored.removeAll { $0.id == id } }
    }
    func addSong(_ songID: String, to id: String) async throws(HubError) -> Playlist {
        try await answer("add \(songID)") { () throws(HubError) in try change(id) { $0.entries.append(entry(songID)) } }
    }
    func removeEntry(_ entryID: String, from id: String) async throws(HubError) -> PlaylistChange {
        try await answer("remove \(entryID)") { () throws(HubError) in
            PlaylistChange(playlist: try change(id) { $0.entries.removeAll { $0.id == entryID } }, message: "Hub only.")
        }
    }
    func moveEntry(_ entryID: String, to index: Int, in id: String) async throws(HubError) -> PlaylistChange {
        try await answer("move \(entryID) \(index)") { () throws(HubError) in
            let changed = try change(id) { playlist in
                let from = playlist.entries.firstIndex { $0.id == entryID }!
                playlist.entries.insert(playlist.entries.remove(at: from), at: index)
            }
            return PlaylistChange(playlist: changed, message: "Hub only.")
        }
    }
    func syncPlaylist(_ id: String) async throws(HubError) -> PlaylistChange {
        try await answer("sync \(id)") { () throws(HubError) in
            PlaylistChange(playlist: try change(id) { _ in }, message: "In step.")
        }
    }
    func libraryPlaylists() async throws(HubError) -> [LibraryPlaylist] { try await answer("library") { [] } }
    func importPlaylist(_ externalID: String) async throws(HubError) -> Playlist {
        try await answer("import \(externalID)") {
            stored.append(playlist("Imported", link: externalID))
            return stored.last!
        }
    }
    func searchSongs(_ text: String) async throws(HubError) -> [Song] { try await answer("search \(text)") { [] } }
    func play(playlist id: String, from entryID: String?) async throws(HubError) {
        try await answer("play \(id) \(entryID ?? "top")") {}
    }
    func play(song id: String) async throws(HubError) { try await answer("play \(id)") {} }
}

/// A playlist whose id is its name, as are the ids of its entries and songs.
func playlist(_ name: String, _ songs: String..., link externalID: String? = nil) -> Playlist {
    .with {
        $0.id = name
        $0.name = name
        $0.revision = 1
        $0.entries = songs.map { entry($0, externalID == nil ? .local : .synced) }
        if let externalID {
            $0.link.externalID = externalID
            $0.link.externalName = "Copy of \(name)"
            $0.link.provider = .appleMusic
        }
    }
}

func entry(_ id: String, _ state: EntryState = .local) -> PlaylistEntry {
    .with {
        $0.id = id
        $0.song.id = id
        $0.song.title = id
        $0.state = state
    }
}
