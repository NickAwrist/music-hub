import SwiftUI

struct PlaylistDraft {
    enum Edit {
        case remove(String)
        case move(String, Int)
    }
    private(set) var entries: [PlaylistEntry] = []
    private(set) var edits: [Edit] = []
    private var revision: Int64
    var cover: CoverChoice?

    init(_ playlist: Playlist) { entries = playlist.entries; revision = playlist.revision }

    mutating func cancel(_ playlist: Playlist) { self = PlaylistDraft(playlist) }

    mutating func move(_ offsets: IndexSet, to position: Int) {
        guard let from = offsets.first, offsets.count == 1 else { return }
        edits.append(.move(entries[from].id, position > from ? position - 1 : position))
        entries.move(fromOffsets: offsets, toOffset: position)
    }

    mutating func remove(_ offsets: IndexSet) {
        for offset in offsets { edits.append(.remove(entries[offset].id)) }
        entries.remove(atOffsets: offsets)
    }

    // Each successful mutation advances the hub revision once. Never replay a
    // positional edit against a different list, even after a partial save.
    @MainActor mutating func save(
        current: () -> Playlist?,
        apply: (Edit) async throws(HubError) -> Void,
        upload: (CoverChoice) async throws(HubError) -> Void
    ) async -> [HubError] {
        var failures: [HubError] = []
        let conflict = HubError(.playlistChanged)
        guard current()?.revision == revision else { return [conflict] }
        while let edit = edits.first {
            do throws(HubError) {
                try await apply(edit)
                edits.removeFirst()
                revision += 1
                guard current()?.revision == revision else { return [conflict] }
            } catch {
                failures.append(error)
                break
            }
        }
        if let cover, current()?.revision == revision {
            do throws(HubError) {
                try await upload(cover)
                self.cover = nil
                revision += 1
            } catch { failures.append(error) }
        }
        if current()?.revision != revision { failures.append(conflict) }
        return failures
    }
}

struct PlaylistArtwork: View {
    let playlist: Playlist
    var choice: CoverChoice?
    var body: some View {
        switch choice {
        case .image(let data):
            if let image = UIImage(data: data) { Image(uiImage: image).resizable().clipShape(.rect(cornerRadius: 12)) }
        case .songID(let id):
            if let song = playlist.entries.first(where: { $0.song.id == id })?.song {
                ArtworkView(source: song.artworkURL.map(ArtworkSource.remote), radius: 12)
            }
        case .automatic, nil:
            PlaylistCover(songs: playlist.entries.map(\.song), custom: choice == nil ? playlist.cover.url : "")
        }
    }
}
