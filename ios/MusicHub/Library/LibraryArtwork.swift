import MediaPlayer
import Observation

/// The store identifier can be absent or shared. Artwork belongs to the device's individual item.
struct LibraryTrack: Sendable {
    let itemID: UInt64
    let metadata: LibrarySong
    let hasArtwork: Bool

    var preview: Song {
        var song = Song(metadata, from: .appleMusic)
        song.id = "library:\(itemID)"
        return song
    }
    var source: ArtworkSource? { hasArtwork ? .library(itemID) : nil }
}

enum ArtworkSource: Hashable, Sendable {
    case remote(URL)
    case library(UInt64)
}

/// The wire types intentionally carry no phone identifiers. Reconcile occurrences in playlist order,
/// then use stable entry and song IDs so an edit cannot move the artwork to a different row.
@MainActor @Observable
final class LibraryArtwork {
    private var entries: [String: UInt64] = [:]
    private var songs: [String: UInt64] = [:]

    private struct Recording: Hashable {
        let title: String
        let artist: String
        let album: String
        let duration: Int64
        init(_ song: Song) {
            title = song.title
            artist = song.artist
            album = song.album
            duration = song.durationMs
        }
    }

    func match(_ playlist: Playlist, tracks: [LibraryTrack]) {
        // Preserve the occurrence assignment across reorders, even for identical uploads.
        var remaining = Dictionary(grouping: tracks, by: \.itemID)
        var retained = Set<String>()
        for entry in playlist.entries {
            guard let id = entries[entry.id], let track = remaining[id]?.last,
                track.hasArtwork, Recording(track.preview) == Recording(entry.song)
            else { continue }
            remaining[id]?.removeLast()
            retained.insert(entry.id)
        }
        let unmatched = tracks.reversed().filter { remaining[$0.itemID]?.popLast() != nil }
        var byRecording = Dictionary(grouping: unmatched) { Recording($0.preview) }
        for entry in playlist.entries {
            if retained.contains(entry.id) { continue }
            let song = entry.song
            let track = byRecording[Recording(song)]?.popLast()
            let id = track?.hasArtwork == true ? track?.itemID : nil
            entries[entry.id] = id
            if !song.id.isEmpty { songs[song.id] = id }
        }
    }

    func remember(_ song: Song, item: UInt64) { songs[song.id] = item }

    func source(for song: Song, entryID: String? = nil) -> ArtworkSource? {
        if let url = song.artworkURL { return .remote(url) }
        if let entryID, let item = entries[entryID] { return .library(item) }
        return songs[song.id].map(ArtworkSource.library)
    }
}

actor LibraryImages {
    static let shared = LibraryImages()
    #if DEBUG && targetEnvironment(simulator)
        private var drawn: [Int: UIImage] = [:]
        private func sampleImage(_ index: Int) async -> UIImage? {
            if let existing = drawn[index] { return existing }
            let image = await DemoLibrary.draw(index)
            drawn[index] = image
            return image
        }
        private var samples: [UInt64: URL] = [:]
        func register(_ url: URL, for id: UInt64) { samples[id] = url }
    #endif

    func image(for id: UInt64, pixels: Int) async throws -> UIImage? {
        #if DEBUG && targetEnvironment(simulator)
            if DemoRail.enabled && (50000..<53200).contains(id) { return await sampleImage(Int(id % 24)) }
            if let url = samples[id] {
                return try await ArtworkLoader.shared.load(.remote(url), pixels: pixels)
            }
        #endif
        guard MPMediaLibrary.authorizationStatus() == .authorized else { return nil }
        let query = MPMediaQuery.songs()
        query.addFilterPredicate(
            MPMediaPropertyPredicate(
                value: NSNumber(value: id),
                forProperty: MPMediaItemPropertyPersistentID))
        guard let item = query.items?.first, item.persistentID == id, !Task.isCancelled else { return nil }
        return item.artwork?.image(at: CGSize(width: pixels, height: pixels))
    }
}

extension HubSession {
    func restoreArtwork(_ playlist: Playlist) async {
        guard playlist.hasLink, playlist.entries.contains(where: { $0.song.artworkURL == nil }) else { return }
        do {
            let tracks = try await library.tracks(playlist.link.externalID)
            guard !Task.isCancelled, playlists.playlist(playlist.id)?.revision == playlist.revision else { return }
            artwork.match(playlist, tracks: tracks)
            if songs.supported == true {
                for entry in playlist.entries where entry.song.needsPhoneCover {
                    if case .library(let item) = artwork.source(for: entry.song, entryID: entry.id) {
                        uploads.enqueue(entry.song, item: item)
                    }
                }
            }
        } catch {
            if !Task.isCancelled { errors.handle(error, during: "Loading Apple Music artwork") }
        }
    }

    func watchArtwork(_ id: String) async {
        guard let playlist = playlists.playlist(id), playlist.hasLink else { return }
        await restoreArtwork(playlist)
        // The server fills in catalog covers asynchronously. Uploads never need a lookup.
        for delay in [2, 4, 8, 16, 30] {
            guard
                playlists.playlist(id)?.entries.contains(where: {
                    $0.song.artworkURL == nil && $0.song.sources.contains { !$0.externalID.isEmpty }
                }) == true
            else { return }
            guard (try? await Task.sleep(for: .seconds(delay))) != nil else { return }
            await playlists.refresh()
        }
    }
}
