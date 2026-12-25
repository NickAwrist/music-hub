import Connect
import Foundation
import SwiftProtobuf

/// Connect RPC client authenticated with the paired device key.
final class HubClient: HubConnection, HubMusic {
    private let pairing: Pairing
    private let deviceName: String
    private let headers: Headers
    private let line: Hub_V1_DeviceServiceClient
    private let device: Hub_V1_DeviceServiceClient
    private let playlistService: Hub_V1_PlaylistServiceClient
    /// Extended timeout for RPCs that wait on phone-library round trips.
    private let slowPlaylistService: Hub_V1_PlaylistServiceClient
    private let playback: Hub_V1_PlaybackServiceClient
    private let catalog: Hub_V1_CatalogServiceClient
    private let songs: Hub_V1_LibraryServiceClient

    init(pairing: Pairing, deviceName: String) {
        self.pairing = pairing
        self.deviceName = deviceName
        headers = ["authorization": ["Bearer \(pairing.deviceKey)"]]
        line = Hub_V1_DeviceServiceClient(client: Self.protocolClient(for: pairing.address, limit: nil))
        // Keep report timeouts well below the server's 35-second silence cutoff.
        device = Hub_V1_DeviceServiceClient(client: Self.protocolClient(for: pairing.address, limit: 10))
        slowPlaylistService = Hub_V1_PlaylistServiceClient(client: Self.protocolClient(for: pairing.address, limit: 130))
        let client = Self.protocolClient(for: pairing.address, limit: 30)
        playlistService = Hub_V1_PlaylistServiceClient(client: client)
        playback = Hub_V1_PlaybackServiceClient(client: client)
        catalog = Hub_V1_CatalogServiceClient(client: client)
        songs = Hub_V1_LibraryServiceClient(client: client)
    }

    // MARK: - Stream

    func events(rails: [Provider]) -> AsyncThrowingStream<HubEvent, any Error> {
        AsyncThrowingStream { continuation in
            let stream = line.connect(headers: headers)
            let reading = Task {
                for await result in stream.results() {
                    switch result {
                    case .headers:
                        break
                    case .message(let message):
                        switch message.event {
                        case .command(let command): continuation.yield(.command(command))
                        case .heartbeat, nil: continuation.yield(.heartbeat)
                        }
                    case .complete(_, let error, _):
                        continuation.finish(throwing: HubError(lineEndedWith: error))
                    }
                }
                continuation.finish(throwing: HubError(lineEndedWith: nil))
            }
            continuation.onTermination = { _ in
                stream.cancel()
                reading.cancel()
            }
            do {
                try stream.send(.with {
                    $0.deviceID = pairing.deviceID
                    $0.deviceName = deviceName
                    $0.rails = rails
                    #if targetEnvironment(simulator)
                    $0.simulated = true
                    #endif
                })
            } catch {
                continuation.finish(throwing: HubError(lineEndedWith: error))
            }
        }
    }

    func send(_ result: ResultReport) async throws(HubError) {
        _ = try await device.reportResult(request: result, headers: headers).unwrap()
    }

    func send(_ playback: PlaybackReport) async throws(HubError) {
        _ = try await device.reportPlayback(request: playback, headers: headers).unwrap()
    }

    // MARK: - Playlists and songs

    func playlists() async throws(HubError) -> [Playlist] {
        try await playlistService.listPlaylists(request: .init(), headers: headers).unwrap().playlists
    }

    func createPlaylist(named name: String) async throws(HubError) -> Playlist {
        try await playlistService.createPlaylist(request: .with { $0.name = name }, headers: headers).unwrap().playlist
    }

    func renamePlaylist(_ id: String, to name: String) async throws(HubError) -> Playlist {
        try await playlistService.renamePlaylist(
            request: .with {
                $0.playlist = id
                $0.name = name
            },
            headers: headers
        ).unwrap().playlist
    }

    func deletePlaylist(_ id: String) async throws(HubError) {
        _ = try await playlistService.deletePlaylist(request: .with { $0.playlist = id }, headers: headers).unwrap()
    }

    func addSong(_ songID: String, to id: String) async throws(HubError) -> Playlist {
        let answer = try await slowPlaylistService.addSongs(
            request: .with {
                $0.playlist = id
                $0.songs = [.with { $0.songID = songID }]
            },
            headers: headers
        ).unwrap()
        if let error = answer.results.first.flatMap(HubError.init(notAdded:)) { throw error }
        return answer.playlist
    }

    func removeEntry(_ entryID: String, from id: String) async throws(HubError) -> PlaylistChange {
        let answer = try await playlistService.removeEntry(
            request: .with {
                $0.playlist = id
                $0.entryID = entryID
            },
            headers: headers
        ).unwrap()
        return PlaylistChange(playlist: answer.playlist, message: answer.message)
    }

    func moveEntry(_ entryID: String, to index: Int, in id: String) async throws(HubError) -> PlaylistChange {
        let answer = try await playlistService.moveEntry(
            request: .with {
                $0.playlist = id
                $0.entryID = entryID
                $0.toIndex = Int32(clamping: index)
            },
            headers: headers
        ).unwrap()
        return PlaylistChange(playlist: answer.playlist, message: answer.message)
    }

    func libraryPlaylists() async throws(HubError) -> [LibraryPlaylist] {
        try await slowPlaylistService.listLibraryPlaylists(request: .init(), headers: headers).unwrap().playlists
    }

    func importPlaylist(_ externalID: String) async throws(HubError) -> Playlist {
        try await slowPlaylistService.linkPlaylist(
            request: .with { $0.externalID = externalID }, headers: headers
        ).unwrap().playlist
    }

    func syncPlaylist(_ id: String) async throws(HubError) -> PlaylistChange {
        let answer = try await slowPlaylistService.syncPlaylist(
            request: .with { $0.playlist = id }, headers: headers
        ).unwrap()
        return PlaylistChange(playlist: answer.playlist, message: answer.message)
    }

    func searchSongs(_ text: String) async throws(HubError) -> [Song] {
        try await catalog.searchSongs(
            request: .with {
                $0.query.text = text
                $0.limit = 25
            },
            headers: headers
        ).unwrap().matches.map(\.song)
    }

    // The hub answers a play by sending this phone a play command like any other.

    func play(playlist id: String, from entryID: String?) async throws(HubError) {
        let answer = try await playback.playPlaylist(
            request: .with {
                $0.playlist = id
                $0.startEntryID = entryID ?? ""
            },
            headers: headers
        ).unwrap()
        if let error = HubError(notPlayed: answer) { throw error }
    }

    func play(song id: String) async throws(HubError) {
        let answer = try await playback.playSong(request: .with { $0.songID = id }, headers: headers).unwrap()
        if let error = HubError(notPlayed: answer) { throw error }
    }

    // MARK: - Pairing

    static func pair(address: URL, code: String, deviceName: String) async throws(HubError) -> Pairing {
        let service = Hub_V1_PairingServiceClient(client: protocolClient(for: address, limit: 15))
        let response = await service.pair(request: .with {
            $0.code = code
            $0.deviceName = deviceName
        })
        let paired = try response.unwrap(pairing: true)
        return Pairing(address: address, deviceID: paired.deviceID, deviceKey: paired.deviceKey)
    }

    /// `limit` is in seconds; nil disables the request timeout for streaming RPCs.
    private static func protocolClient(for address: URL, limit: TimeInterval?) -> ProtocolClient {
        let configuration = URLSessionConfiguration.ephemeral
        if let limit { configuration.timeoutIntervalForRequest = limit }
        return ProtocolClient(
            httpClient: URLSessionHTTPClient(configuration: configuration),
            config: ProtocolClientConfig(host: address.absoluteString, codec: ProtoCodec(), timeout: limit))
    }
}

private extension ResponseMessage {
    func unwrap(pairing: Bool = false) throws(HubError) -> Output {
        switch result {
        case .success(let message): return message
        case .failure(let error): throw HubError(error, pairing: pairing)
        }
    }
}

extension HubClient {
    /// Unimplemented on a pre-library server is a capability result, not a pairing error.
    func page(_ view: SongView, offset: Int) async throws(HubError) -> SongPage? {
        let response = await songs.listSongs(request: .with {
            $0.view = view
            $0.offset = Int32(clamping: offset)
            $0.limit = 250
        }, headers: headers)
        if case .failure(let error) = response.result, error.code == .unimplemented { return nil }
        return try response.unwrap()
    }

    func details(_ id: String) async throws(HubError) -> Hub_V1_GetSongResponse {
        try await songs.getSong(request: .with { $0.songID = id }, headers: headers).unwrap()
    }

    func keep(_ id: String) async throws(HubError) -> Song {
        let answer = try await songs.addToLibrary(request: .with {
            $0.songs = [.with { $0.songID = id }]
        }, headers: headers).unwrap()
        guard let result = answer.results.first else { throw HubError(.notFound) }
        guard result.hasSong else {
            var error = HubError(result.hasError ? result.error.reason : .notFound)
            error.said = result.hasError ? result.error.message : result.message
            throw error
        }
        return result.song
    }

    func removeSong(_ id: String) async throws(HubError) {
        _ = try await songs.removeFromLibrary(request: .with { $0.songID = id }, headers: headers).unwrap()
    }

    func importSongs(_ tracks: [LibraryTrack]) async throws(HubError) -> [Song] {
        try await songs.importSongs(request: .with { $0.songs = tracks.map(\.metadata) }, headers: headers).unwrap().songs
    }

    func sendCover(_ data: Data, for id: String) async throws(HubError) -> Song {
        try await songs.setSongCover(request: .with {
            $0.songID = id
            $0.image = data
        }, headers: headers).unwrap().song
    }

    func changeCover(_ choice: CoverChoice, for id: String) async throws(HubError) -> Playlist {
        try await playlistService.setPlaylistCover(request: .with {
            $0.playlist = id
            $0.cover = choice
        }, headers: headers).unwrap().playlist
    }

    func play(_ view: SongView, from id: String) async throws(HubError) {
        let response = try await playback.playLibrary(request: .with {
            $0.view = view
            $0.startSongID = id
        }, headers: headers).unwrap()
        if let error = HubError(notPlayed: response) { throw error }
    }
}
