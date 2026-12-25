import SwiftUI

struct SearchTab: View {
    let session: HubSession

    var body: some View {
        NavigationStack {
            SongSearchView(session: session) { song in
                if session.songs.supported == true { KeepButton(song: song, session: session) }
                AddToPlaylistMenu(song: song, session: session)
            }
                .navigationTitle("Search")
        }
    }
}

struct AddSongsSheet: View {
    let playlistID: String
    let session: HubSession
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            SongSearchView(session: session, dismissSheet: { dismiss() }) {
                AddToThisButton(song: $0, playlistID: playlistID, session: session)
            }
            .navigationTitle("Add Songs")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } } }
        }
    }
}

private struct SongSearchView<Add: View>: View {
    let session: HubSession
    let dismissSheet: (() -> Void)?
    @ViewBuilder let add: (Song) -> Add
    @State private var text = ""
    @State private var results: Loaded<[Song]>

    init(session: HubSession, dismissSheet: (() -> Void)? = nil, @ViewBuilder add: @escaping (Song) -> Add) {
        self.session = session
        self.dismissSheet = dismissSheet
        self.add = add
        _results = State(initialValue: Loaded(errors: session.errors))
    }

    var body: some View {
        List {
            if let songs = results.value, !songs.isEmpty {
                StaleNotice(problem: results.problem)
                ForEach(songs, id: \.id) { song in
                    HStack {
                        Button {
                            play(song)
                        } label: {
                            SongRow(song: song, showsDuration: false)
                        }
                        .foregroundStyle(.primary)
                        add(song).labelStyle(.iconOnly).frame(minWidth: 44, minHeight: 44)
                    }
                    .musicRow()
                    .buttonStyle(.borderless)
                }
            }
        }
        .listStyle(.plain)
        .overlay {
            if query.isEmpty {
                ContentUnavailableView(
                    "Find a song", systemImage: "magnifyingglass", description: Text("Search by title, artist or film.")
                )
            } else {
                ListState(
                    isLoaded: results.value != nil, isEmpty: results.value?.isEmpty == true,
                    problem: results.problem, retry: search
                ) { ContentUnavailableView.search(text: query) }
            }
        }
        .searchable(text: $text, prompt: "Songs")
        .autocorrectionDisabled()
        .task(id: query) {
            guard !query.isEmpty else { return results.clear() }
            // Debounce typing before querying the catalog.
            guard (try? await Task.sleep(for: .milliseconds(400))) != nil else { return }
            await search()
        }
    }

    private var query: String { text.trimmingCharacters(in: .whitespaces) }

    private func search() async {
        await results.load("Searching for songs") { () throws(HubError) in try await session.client.searchSongs(query) }
    }

    private func play(_ song: Song) {
        let hub = session.client
        session.playback.start(song, afterSheet: dismissSheet != nil) { () throws(HubError) in
            try await hub.play(song: song.id)
        }
        dismissSheet?()
    }
}
