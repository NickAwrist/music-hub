import SwiftUI

struct LibraryView: View {
    let session: HubSession
    private enum Page { case imports }
    @State private var path = NavigationPath()

    var body: some View {
        NavigationStack(path: $path) {
            HubPlaylistsView(session: session) { path.append(Page.imports) }
                .navigationTitle("Playlists")
                .navigationDestination(for: String.self) { PlaylistView(id: $0, session: session) }
                .navigationDestination(for: Page.self) { _ in
                    PhoneLibraryView(session: session)
                        .navigationTitle("Import Playlists")
                }
                .navigationDestination(for: LibraryPlaylist.self) { PhonePlaylistView(playlist: $0, session: session) }
        }
    }
}

private struct HubPlaylistsView: View {
    @Environment(\.scenePhase) private var phase
    let session: HubSession
    let onBringIn: () -> Void
    @State private var creating: PersonRequest
    @State private var isNaming = false
    @State private var filter = ""
    @State private var name = ""

    init(session: HubSession, onBringIn: @escaping () -> Void) {
        self.session = session
        self.onBringIn = onBringIn
        _creating = State(initialValue: PersonRequest(errors: session.errors))
    }

    var body: some View {
        let store = session.playlists
        let shown = store.playlists?.filter { filter.isEmpty || $0.name.localizedStandardContains(filter) }
        List {
            if let shown, !shown.isEmpty {
                StaleNotice(problem: store.problem)
                ForEach(shown, id: \.id) { playlist in
                    NavigationLink(value: playlist.id) {
                        PlaylistRow(
                            name: playlist.name, songs: playlist.entries.count,
                            provider: playlist.hasLink ? playlist.link.provider : nil
                        ) {
                            PlaylistCover(songs: playlist.entries.map(\.song), custom: playlist.cover.url)
                            .task(id: phase == .active ? playlist.revision : nil) {
                                if phase == .active { await session.restoreArtwork(playlist) }
                            }
                        }
                    }
                }.musicRow(coverWidth: 56)
            }
        }
        .listStyle(.plain)
        .searchable(text: $filter, prompt: "Find a playlist")
        .overlay {
            if !filter.isEmpty, shown?.isEmpty == true, store.playlists?.isEmpty == false {
                ContentUnavailableView.search(text: filter)
            }
            ListState(
                isLoaded: store.playlists != nil, isEmpty: store.playlists?.isEmpty == true,
                problem: store.problem, retry: store.refresh
            ) {
                ContentUnavailableView {
                    Label("No playlists yet", systemImage: "music.note.list")
                } description: {
                    Text("Create a playlist here or import one from Apple Music.")
                } actions: {
                    Button("New Playlist", action: startNaming).buttonStyle(.borderedProminent)
                    Button("Import from \(session.library.provider.icon.label)", action: onBringIn)
                }
            }
        }
        .toolbar {
            ToolbarItem(placement: .topBarLeading) { SettingsGear() }
            ToolbarItemGroup(placement: .primaryAction) {
                Button("Import", systemImage: "square.and.arrow.down", action: onBringIn)
                Button("New Playlist", systemImage: "plus", action: startNaming).disabled(creating.isRunning)
            }
        }
        .nameAlert("New Playlist", isPresented: $isNaming, name: $name, confirm: "Create") { name in
            Task {
                await creating.run("Making a playlist") { () throws(HubError) in _ = try await store.create(named: name)
                }
            }
        }
        .failureAlert("Playlist not made", $creating.failure)
        .task { await store.refresh() }
        .refreshable { await store.refresh() }
    }

    private func startNaming() {
        name = ""
        isNaming = true
    }
}

struct PlaylistRow<Cover: View>: View {
    let name: String
    let songs: Int
    let provider: Provider?
    var isAdded = false
    @ViewBuilder let cover: () -> Cover

    var body: some View {
        HStack(spacing: 12) {
            cover().frame(width: 56, height: 56)
            VStack(alignment: .leading) {
                Text(name).font(.headline)
                Text(songs == 1 ? "1 song" : "\(songs) songs").font(.subheadline).foregroundStyle(.secondary)
            }
            Spacer()
            if let provider { SourceIcon(provider: provider) }
            if isAdded {
                Label("Added", systemImage: "checkmark.circle.fill").font(.footnote).foregroundStyle(.secondary)
            }
        }
    }
}
