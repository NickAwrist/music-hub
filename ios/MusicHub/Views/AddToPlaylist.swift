import SwiftUI

struct AddToPlaylistMenu: View {
    let song: Song
    let session: HubSession
    @State private var adding: PersonRequest
    @State private var addedTo: String?
    @State private var isNaming = false
    @State private var name = ""

    init(song: Song, session: HubSession) {
        self.song = song
        self.session = session
        _adding = State(initialValue: PersonRequest(errors: session.errors))
    }

    var body: some View {
        Menu {
            Button("New Playlist…", systemImage: "plus") {
                name = ""
                isNaming = true
            }
            Section {
                ForEach(session.playlists.playlists ?? [], id: \.id) { playlist in
                    Button(playlist.name) { add(to: { playlist }) }
                }
            }
        } label: {
            if adding.isRunning {
                ProgressView().accessibilityLabel("Adding song")
            } else if let addedTo {
                Label("Added to \(addedTo)", systemImage: "checkmark")
            } else {
                Label("Add to Playlist", systemImage: "text.badge.plus")
            }
        }
        .disabled(adding.isRunning)
        .nameAlert("New Playlist", isPresented: $isNaming, name: $name, confirm: "Create") { name in
            add { () throws(HubError) in try await session.playlists.create(named: name) }
        }
        .failureAlert("Not added", $adding.failure)
    }

    private func add(to playlist: @escaping () async throws(HubError) -> Playlist) {
        Task {
            await adding.run("Adding a song") { () throws(HubError) in
                let playlist = try await playlist()
                try await session.playlists.add(song, to: playlist.id)
                session.songs.mark(song.id, kept: true)
                addedTo = playlist.name
            }
        }
    }
}

struct AddToThisButton: View {
    let song: Song
    let playlistID: String
    let session: HubSession
    @State private var adding: PersonRequest
    @State private var isAdded = false

    init(song: Song, playlistID: String, session: HubSession) {
        self.song = song
        self.playlistID = playlistID
        self.session = session
        _adding = State(initialValue: PersonRequest(errors: session.errors))
    }

    var body: some View {
        Button {
            Task {
                isAdded = await adding.run("Adding a song") { () throws(HubError) in
                    try await session.playlists.add(song, to: playlistID)
                    session.songs.mark(song.id, kept: true)
                }
            }
        } label: {
            if adding.isRunning {
                ProgressView().accessibilityLabel("Adding song")
            } else {
                Label(isAdded ? "Added" : "Add", systemImage: isAdded ? "checkmark" : "plus.circle")
            }
        }
        .disabled(adding.isRunning || isAdded)
        .failureAlert("Not added", $adding.failure)
    }
}
