import Foundation
import Testing

@testable import MusicHub

@Test func requestsArtworkAtDisplayResolution() throws {
    let original = try #require(URL(string: "https://is1-ssl.mzstatic.com/image/thumb/cover/600x600bb.jpg"))
    #expect(original.cover(pixels: 1188).lastPathComponent == "1188x1188bb.jpg")
    let other = try #require(URL(string: "https://music.example.com/600x600bb.jpg"))
    #expect(other.cover(pixels: 1188) == other)
}

@MainActor
@Test func mosaicsUseFourDistinctAlbumsOrOneCover() {
    func track(_ name: String, _ image: String) -> Song {
        .with {
            $0.album = name
            $0.sources = [.with { $0.artworkURL = "https://is1-ssl.mzstatic.com/image/thumb/\(image).jpg" }]
        }
    }
    let songs = [
        track("Concertos", "a/600x600bb"), track("Concertos", "other/600x600bb"),
        track("", "a/100x100bb"), track("Sonatas", "b/600x600bb"),
        track("Partitas", "c/600x600bb"), track("Etudes", "d/600x600bb"),
    ]
    #expect(
        PlaylistCover.covers(Array(songs.dropLast())) == [songs[0]].compactMap(\.artworkURL).map(ArtworkSource.remote))
    #expect(PlaylistCover.covers(songs) == [0, 3, 4, 5].compactMap { songs[$0].artworkURL }.map(ArtworkSource.remote))
}

@MainActor
@Test func importedUploadsKeepTheirOwnArtworkUntilServerArtArrives() throws {
    let metadata = LibrarySong.with { $0.title = "Home recording" }
    let tracks = [12, 35].map { LibraryTrack(itemID: UInt64($0), metadata: metadata, hasArtwork: true) }
    #expect(tracks[0].preview.artworkURL == nil)
    #expect(tracks[0].source == .library(12))
    let imported = Playlist.with {
        $0.entries = ["a", "b"].map { id in
            .with {
                $0.id = id
                $0.song.id = id
                $0.song.title = metadata.title
            }
        }
    }
    let artwork = LibraryArtwork()
    artwork.match(imported, tracks: tracks)
    let second = imported.entries[1]
    #expect(artwork.source(for: second.song, entryID: second.id) == .library(35))
    var reordered = imported
    reordered.entries.reverse()
    artwork.match(reordered, tracks: tracks)
    #expect(artwork.source(for: second.song, entryID: second.id) == .library(35))
    var refreshed = second.song
    let url = try #require(URL(string: "https://music.example.com/art.jpg"))
    refreshed.sources = [.with { $0.artworkURL = url.absoluteString }]
    #expect(artwork.source(for: refreshed, entryID: second.id) == .remote(url))
    #expect(LibraryTrack(itemID: 96, metadata: metadata, hasArtwork: false).source == nil)
}
