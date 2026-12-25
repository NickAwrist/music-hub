protocol HubMusic: Sendable {
    func playlists() async throws(HubError) -> [Playlist]
    func createPlaylist(named name: String) async throws(HubError) -> Playlist
    func renamePlaylist(_ id: String, to name: String) async throws(HubError) -> Playlist
    func deletePlaylist(_ id: String) async throws(HubError)
    func addSong(_ songID: String, to id: String) async throws(HubError) -> Playlist
    func removeEntry(_ entryID: String, from id: String) async throws(HubError) -> PlaylistChange
    /// `index` is the 0-based target index in the updated list.
    func moveEntry(_ entryID: String, to index: Int, in id: String) async throws(HubError) -> PlaylistChange
    func syncPlaylist(_ id: String) async throws(HubError) -> PlaylistChange

    /// Fetches playlists from the phone's library through the server.
    func libraryPlaylists() async throws(HubError) -> [LibraryPlaylist]
    /// Imports a phone library playlist into the server and links them.
    func importPlaylist(_ externalID: String) async throws(HubError) -> Playlist

    func searchSongs(_ text: String) async throws(HubError) -> [Song]
    /// Starts at `entryID`, or at the first entry when nil.
    func play(playlist id: String, from entryID: String?) async throws(HubError)
    func play(song id: String) async throws(HubError)
}

/// Updated playlist and any note about changes not applied to the linked library copy.
struct PlaylistChange: Sendable {
    var playlist: Playlist
    var message = ""
}
