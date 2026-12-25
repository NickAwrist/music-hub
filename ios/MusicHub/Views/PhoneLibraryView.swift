import SwiftUI

struct PhoneLibraryView: View {
    let session: HubSession
    @State private var library: Loaded<[LibraryPlaylist]>
    @State private var filter = ""

    init(session: HubSession) {
        self.session = session
        _library = State(initialValue: Loaded(errors: session.errors))
    }

    var body: some View {
        let shown = library.value?.named(filter)
        List {
            if let shown, !shown.isEmpty {
                Section {
                    StaleNotice(problem: library.problem)
                    ForEach(shown, id: \.externalID) { playlist in
                        NavigationLink(value: playlist) {
                            PlaylistRow(
                                name: playlist.name, songs: Int(playlist.songCount),
                                provider: session.library.provider,
                                isAdded: session.playlists.playlist(linkedTo: playlist.externalID) != nil
                            ) {
                                if let linked = session.playlists.playlist(linkedTo: playlist.externalID),
                                    linked.hasCover
                                {
                                    PlaylistArtwork(playlist: linked)
                                } else {
                                    LibraryCover(id: playlist.externalID, session: session)
                                }
                            }
                        }
                    }.musicRow(coverWidth: 56)
                } footer: {
                    Text("New songs also sync to \(session.library.provider.icon.label).").font(.footnote).foregroundStyle(.secondary)
                }.listSectionSeparator(.hidden)
            }
        }
        .listStyle(.plain)
        .overlay {
            ListState(isLoaded: shown != nil, isEmpty: shown?.isEmpty == true, problem: library.problem, retry: load) {
                if filter.isEmpty {
                    ContentUnavailableView(
                        "No playlists in \(session.library.provider.icon.label)", systemImage: "music.note.list")
                } else {
                    ContentUnavailableView.search(text: filter)
                }
            }
        }
        .searchable(text: $filter, prompt: "Filter by name")
        .task { await load() }
        .refreshable { await load() }
    }

    /// Unstructured Task so pull-to-refresh cancellation does not abort the load.
    private func load() async {
        await Task {
            await library.load("Loading the phone’s playlists") { () throws(HubError) in
                try await session.client.libraryPlaylists()
            }
        }.value
    }
}

struct PhonePlaylistView: View {
    let playlist: LibraryPlaylist
    @Environment(\.scenePhase) private var phase
    let session: HubSession
    @State private var songs: Loaded<[LibraryTrack]>
    @State private var adding: PersonRequest

    init(playlist: LibraryPlaylist, session: HubSession) {
        self.playlist = playlist
        self.session = session
        _songs = State(initialValue: Loaded(errors: session.errors))
        _adding = State(initialValue: PersonRequest(errors: session.errors))
    }

    var body: some View {
        List {
            if let tracks = songs.value, !tracks.isEmpty {
                PlaylistHeader(name: playlist.name, songs: tracks.map(\.preview), provider: session.library.provider) {
                    if let linked, linked.hasCover {
                        PlaylistArtwork(playlist: linked)
                    } else {
                        LibraryCover(id: playlist.externalID, session: session, size: 218)
                    }
                } actions: {
                    addButton
                }
            }
            Section {
                ForEach(Array((songs.value ?? []).enumerated()), id: \.offset) { index, track in
                    let song = preview(track, at: index)
                    SongRow(song: song, artwork: song.artworkURL.map(ArtworkSource.remote) ?? track.source)
                }
                .musicRow()
            }
        }
        .listStyle(.plain)
        .overlay {
            ListState(
                isLoaded: songs.value != nil, isEmpty: songs.value?.isEmpty == true, problem: songs.problem, retry: load
            ) {
                ContentUnavailableView("No songs in this playlist", systemImage: "music.note")
            }
        }
        .navigationBarTitleDisplayMode(.inline)
        .awakeDuringImport(adding.isRunning)
        .failureAlert("Not added", $adding.failure)
        .task { await load() }
        .task(id: phase == .active ? linked?.id : nil) {
            if phase == .active, let linked { await session.watchArtwork(linked.id) }
        }
    }

    private var linked: Playlist? { session.playlists.playlist(linkedTo: playlist.externalID) }

    private func preview(_ track: LibraryTrack, at index: Int) -> Song {
        guard let entries = linked?.entries, entries.indices.contains(index),
            entries[index].song.title == track.metadata.title,
            entries[index].song.artist == track.metadata.artist,
            entries[index].song.artworkURL != nil
        else { return track.preview }
        return entries[index].song
    }

    @ViewBuilder
    private var addButton: some View {
        if let linked {
            NavigationLink(value: linked.id) { Label("In Music Hub", systemImage: "checkmark.circle.fill") }
        } else {
            Button {
                Task {
                    await adding.run("Bringing in a playlist") { () throws(HubError) in
                        let result = try await session.playlists.importPlaylist(playlist.externalID)
                        session.artwork.match(result, tracks: songs.value ?? [])
                    }
                }
            } label: {
                HStack {
                    Image(systemName: "plus.circle.fill")
                    Text("Add to Music Hub")
                    if adding.isRunning {
                        Spacer()
                        ProgressView().accessibilityLabel("Importing playlist")
                    }
                }
                .frame(maxWidth: .infinity)
            }
            .primaryAction().disabled(adding.isRunning)
        }
    }

    private func load() async {
        await songs.load("Reading a playlist on the phone") { () throws(HubError) in
            do {
                return try await session.library.tracks(playlist.externalID)
            } catch {
                throw HubError(error)
            }
        }
    }
}

extension [LibraryPlaylist] {
    func named(_ filter: String) -> [LibraryPlaylist] {
        filter.isEmpty ? self : self.filter { $0.name.localizedStandardContains(filter) }
    }
}
