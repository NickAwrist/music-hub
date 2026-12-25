import SwiftUI

struct PlaylistView: View {
    @Environment(\.scenePhase) private var phase
    let session: HubSession
    @Environment(\.dismiss) private var dismiss
    @Environment(\.dynamicTypeSize) private var type
    @State private var page: PlaylistPage
    @State private var draft = PlaylistDraft(Playlist())
    @State private var saving = false
    @State private var editMode = EditMode.inactive
    @State private var isAddingSongs = false
    @State private var isRenaming = false
    @State private var isDeleting = false
    @State private var newName = ""

    init(id: String, session: HubSession) {
        self.session = session
        _page = State(initialValue: PlaylistPage(id: id, store: session.playlists, errors: session.errors))
    }

    var body: some View {
        List {
            if let playlist = page.playlist { content(playlist) }
        }
        .overlay {
            if page.playlist == nil && session.playlists.playlists != nil {
                ContentUnavailableView("Playlist not found", systemImage: "music.note.list")
            }
        }
        .listStyle(.plain)
        .navigationBarTitleDisplayMode(.inline)
        .navigationBarBackButtonHidden(editMode.isEditing && page.playlist != nil)
        .disabled(saving)
        .toolbar { if let playlist = page.playlist { toolbar(playlist) } }
        .environment(\.editMode, $editMode)
        .sheet(isPresented: $isAddingSongs, onDismiss: session.playback.sheetDismissed) {
            AddSongsSheet(playlistID: page.id, session: session)
        }
        .nameAlert("Rename Playlist", isPresented: $isRenaming, name: $newName, confirm: "Rename") { name in
            Task { await page.rename(to: name) }
        }
        .failureAlert("Playlist", $page.failure)
        .task { await session.playlists.refresh() }
        .task(id: phase == .active ? page.playlist?.link.externalID : nil) {
            if phase == .active { await session.watchArtwork(page.id) }
        }
        .refreshable { if !editMode.isEditing { await page.refresh() } }
    }

    @ViewBuilder
    private func content(_ playlist: Playlist) -> some View {
        Section {
            StaleNotice(problem: session.playlists.problem)
            if let notice = page.notice {
                Label(notice, systemImage: "info.circle").font(.footnote).foregroundStyle(.secondary)
            }
            Group {
                PlaylistHeader(
                    name: playlist.name, songs: playlist.entries.map(\.song),
                    provider: playlist.hasLink ? playlist.link.provider : nil, editing: editMode.isEditing
                ) {
                    if editMode.isEditing && session.songs.supported == true {
                        EditCover(playlist: playlist, session: session, choice: $draft.cover)
                    } else {
                        PlaylistArtwork(playlist: playlist)
                    }
                } actions: {
                    let layout = type >= .xxLarge ? AnyLayout(VStackLayout()) : AnyLayout(HStackLayout())
                    layout {
                        if !playlist.entries.isEmpty {
                            Button {
                                play(from: nil)
                            } label: {
                                PlaylistActionLabel(title: "Play", symbol: "play.fill").foregroundStyle(.white)
                            }.primaryAction()
                        }
                        Button {
                            isAddingSongs = true
                        } label: {
                            PlaylistActionLabel(title: "Add Songs", symbol: "plus")
                        }.buttonStyle(.bordered)
                    }.font(.headline)
                }
            }
        }
        Section {
            ForEach(editMode.isEditing ? draft.entries : playlist.entries, id: \.id) { entry in
                if editMode.isEditing {
                    SongRow(entry: entry, linkedProvider: playlist.hasLink ? playlist.link.provider : nil)
                } else {
                    Button {
                        play(from: entry.id)
                    } label: {
                        SongRow(entry: entry, linkedProvider: playlist.hasLink ? playlist.link.provider : nil)
                    }
                    .foregroundStyle(.primary)
                    .contextMenu {
                        Button("Play", systemImage: "play.fill") { play(from: entry.id) }
                        Button("Remove", systemImage: "trash", role: .destructive) {
                            Task { await page.remove(entry) }
                        }
                    }
                }
            }
            .onMove { source, destination in draft.move(source, to: destination) }
            .onDelete { offsets in
                if editMode.isEditing { draft.remove(offsets) } else { Task { await page.remove(at: offsets) } }
            }
            .musicRow()
        }
    }

    @ToolbarContentBuilder
    private func toolbar(_ playlist: Playlist) -> some ToolbarContent {
        if editMode.isEditing {
            ToolbarItem(placement: .cancellationAction) {
                Button("Cancel") {
                    draft.cancel(playlist)
                    editMode = .inactive
                }.disabled(saving)
            }
            ToolbarItem(placement: .confirmationAction) {
                Button("Done") { save() }.disabled(saving)
            }
        } else {
            ToolbarItem(placement: .primaryAction) {
                Button("Edit") {
                    draft = PlaylistDraft(playlist)
                    editMode = .active
                }
            }
            ToolbarItem(placement: .primaryAction) {
                Menu("More", systemImage: "ellipsis") {
                    Button("Add Songs", systemImage: "plus") { isAddingSongs = true }
                    Button("Rename", systemImage: "pencil") {
                        newName = playlist.name
                        isRenaming = true
                    }
                    Button("Delete", systemImage: "trash", role: .destructive) { isDeleting = true }
                }
                .confirmationDialog("Delete “\(playlist.name)”?", isPresented: $isDeleting, titleVisibility: .visible) {
                    Button("Delete", role: .destructive) {
                        Task { if await page.delete() { dismiss() } }
                    }
                } message: {
                    if playlist.hasLink {
                        Text(
                            "Removes this playlist from Music Hub. Your \(playlist.link.provider.icon.label) playlist will not be changed."
                        )
                    } else {
                        Text("Removes this playlist from Music Hub.")
                    }
                }
            }
        }

    }

    private func save() {
        saving = true
        Task {
            defer { saving = false }
            let store = session.playlists
            await store.refresh()
            if let problem = store.problem {
                page.failure = problem
                return
            }
            var remaining = draft
            let failures = await remaining.save(current: { page.playlist }) { edit throws(HubError) in
                switch edit {
                case .remove(let id):
                    _ = try await store.remove(id, from: page.id)
                case .move(let id, let index):
                    guard let entries = page.playlist?.entries, entries.indices.contains(index) else {
                        throw HubError(.playlistChanged)
                    }
                    _ = try await store.move(id, to: index, in: page.id)
                }
            } upload: { choice throws(HubError) in
                try await store.setCover(choice, for: page.id, client: session.client)
            }
            draft = remaining
            if failures.isEmpty
                || failures.contains(where: {
                    [.phone(.playlistChanged), .hub(.notFound), .hub(.invalidRequest)].contains($0.reason)
                })
            {
                editMode = .inactive
            }
            let messages = failures.compactMap { session.errors.handle($0, during: "Saving playlist").sentence }
            if !messages.isEmpty { page.failure = messages.joined(separator: "\n") }
        }
    }

    private func play(from entryID: String?) {
        guard let entry = page.playlist?.entries.first(where: { entryID == nil || $0.id == entryID }) else { return }
        let store = session.playlists
        let id = page.id
        session.playback.start(entry.song) { () throws(HubError) in try await store.play(id, from: entryID) }
    }
}
