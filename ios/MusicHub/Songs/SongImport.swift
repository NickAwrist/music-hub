import Foundation
import Observation
import UIKit

@MainActor @Observable
final class SongImport {
    private(set) var completed = 0
    private(set) var running = false
    private(set) var stopping = false
    let tracks: [LibraryTrack]
    init(_ tracks: [LibraryTrack]) { self.tracks = tracks }

    // Finish the outstanding batch. Retrying a lost response is safe on the hub.
    func stop() { stopping = true }
    func run(send: ([LibraryTrack]) async throws -> Void) async throws {
        guard !running else { return }
        stopping = false
        running = true
        defer { running = false }
        while completed < tracks.count && !stopping {
            try Task.checkCancellation()
            #if DEBUG && targetEnvironment(simulator)
                if DemoRail.enabled && CommandLine.arguments.contains("-slow-import") {
                    try await Task.sleep(for: .seconds(1))
                    if stopping { return }
                }
            #endif
            let batch = Array(tracks.dropFirst(completed).prefix(250))
            try await send(batch)
            completed += batch.count
        }
    }
}

extension Song {
    var needsPhoneCover: Bool { artworkURL == nil && !sources.contains { !$0.externalID.isEmpty } }
}

@MainActor
final class CoverUploads {
    private let songs: SongStore
    private let client: HubClient
    private let errors: ErrorHandler
    private var queue: [String: UInt64] = [:]
    private var worker: Task<Void, Never>?
    private var closed = false

    init(client: HubClient, errors: ErrorHandler, songs: SongStore) {
        self.songs = songs
        self.client = client
        self.errors = errors
    }

    func close() {
        closed = true
        worker?.cancel()
        queue.removeAll()
    }

    func enqueue(_ song: Song, item: UInt64) {
        guard !closed, song.needsPhoneCover else { return }
        queue[song.id] = item
        if worker == nil {
            worker = Task(priority: .utility) {
                defer { worker = nil }
                while !Task.isCancelled, let (id, item) = queue.first {
                    queue[id] = nil
                    do {
                        guard let image = try await LibraryImages.shared.image(for: item, pixels: 600),
                            let data = await CoverImage.jpeg(image, side: 600)
                        else { continue }
                        try Task.checkCancellation()
                        // Each upload advances the revision. Let a multi-page read finish first.
                        while songs.loading { try await Task.sleep(for: .milliseconds(100)) }
                        _ = try await client.sendCover(data, for: id)
                    } catch {
                        if !Task.isCancelled && HubError(error).reason != .hub(.alreadyExists) {
                            errors.handle(error, during: "Saving song artwork")
                        }
                    }
                }
            }
        }
    }
}

extension HubSession {
    func importBatch(_ tracks: [LibraryTrack]) async throws {
        let saved = try await client.importSongs(tracks)
        for (track, song) in zip(tracks, saved) {
            songs.mark(song.id, kept: true)
            if track.hasArtwork, song.artworkURL == nil {
                artwork.remember(song, item: track.itemID)
                uploads.enqueue(song, item: track.itemID)
            }
        }
    }
}
