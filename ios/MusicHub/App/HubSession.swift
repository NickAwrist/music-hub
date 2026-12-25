import Foundation

/// Owns the active stream, command runner, and data stores for one server pairing.
@MainActor
final class HubSession {
    let songs: SongStore
    let uploads: CoverUploads
    let artwork = LibraryArtwork()
    let playback: Playback
    let client: HubClient
    let link: HubLink
    let errors: ErrorHandler
    let playlists: PlaylistStore
    let library: any LibraryPlaylists
    private let reporter: HubReporter
    private let runner: CommandRunner
    private let player: Player

    init(
        pairing: Pairing, deviceName: String, player: Player,
        library: any LibraryPlaylists, store: CommandStore, log: ConnectionLog,
        onPairAgain: @escaping (String) -> Void
    ) {
        let client = HubClient(pairing: pairing, deviceName: deviceName)
        let errors = ErrorHandler(log: log, onPairAgain: onPairAgain)
        #if DEBUG && targetEnvironment(simulator)
        let library: any LibraryPlaylists = DemoRail.enabled ? DemoLibrary(hub: client) : library
        #endif
        let reporter = HubReporter(connection: client, store: store, errors: errors)
        let runner = CommandRunner(
            deviceID: pairing.deviceID, player: player, library: library,
            store: store, reporter: reporter, log: log, errors: errors)
        let link = HubLink(connection: client, rails: player.providers, log: log, errors: errors)
        songs = SongStore(errors: errors) { (view, offset) throws(HubError) in try await client.page(view, offset: offset) }
        uploads = CoverUploads(client: client, errors: errors, songs: songs)
        self.runner = runner
        self.client = client
        self.reporter = reporter
        self.player = player
        self.link = link
        self.errors = errors
        self.library = library
        playlists = PlaylistStore(hub: client, errors: errors)

        var lastLine = ""
        playback = Playback(player: player, errors: errors)
        player.onChange = { [weak playback] in
            playback?.reported($0)
            reporter.send($0.report(deviceID: pairing.deviceID))
            let line = $0.logLine
            if line != lastLine { log.add(line) }
            lastLine = line
        }
        link.onConnected = {
            player.refresh()
            reporter.flush()
        }
        link.onHeartbeat = { player.refresh() }
        link.onCommand = { runner.handle($0) }
        link.start()
    }

    func close() {
        player.onChange = nil
        link.onCommand = nil
        link.onHeartbeat = nil
        link.onConnected = nil
        uploads.close()
        playback.close()
        runner.close()
        errors.close()
        link.stop()
        reporter.stop()
    }
}
