import Foundation

/// The playlists in the phone's own music library.
protocol LibraryPlaylists: Sendable {
    var provider: Provider { get }
    func covers(_ externalID: String) async throws -> [ArtworkSource]
    func allTracks() async throws -> [LibraryTrack]
    func tracks(_ externalID: String) async throws -> [LibraryTrack]
    func list() async throws -> [LibraryPlaylist]
    func read(_ externalID: String) async throws -> LibraryPlaylistContents
    func create(name: String, catalogIDs: [String]) async throws -> LibraryChange
    func add(_ catalogIDs: [String], to externalID: String) async throws -> LibraryChange
}

extension LibraryPlaylists {
    func covers(_ externalID: String) async throws -> [ArtworkSource] {
        var albums = Set<String>()
        var covers = [ArtworkSource]()
        for track in try await tracks(externalID) {
            guard let source = track.source, albums.insert(track.metadata.album.lowercased()).inserted else { continue }
            covers.append(source)
            if covers.count == 4 { break }
        }
        return covers
    }
}

/// Updated library playlist contents and any note about tracks not added.
struct LibraryChange: Sendable {
    var contents: LibraryPlaylistContents
    var note = ""
}

extension Song {
    /// Builds a display `Song` from a phone `LibrarySong` before server import.
    init(_ song: LibrarySong, from provider: Provider) {
        self.init()
        title = song.title
        artist = song.artist
        album = song.album
        durationMs = song.durationMs
        sources = [
            .with {
                $0.provider = provider
                $0.externalID = song.catalogID
            }
        ]
    }
}
