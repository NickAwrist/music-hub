import SwiftUI

struct SongsView: View {
    let session: HubSession
    @State private var text = ""
    @State private var importing = false
    @State private var info: String?
    @State private var title = ""
    @State private var adding: Song?
    @AppStorage("songSort") private var sort = SongSort.recentlyAdded.rawValue
    @Environment(\.scenePhase) private var phase
    private var store: SongStore { session.songs }
    private var query: SongView {
        .with {
            $0.sort = SongSort(rawValue: sort) ?? .recentlyAdded
            $0.text = text.trimmingCharacters(in: .whitespaces)
        }
    }

    var body: some View {
        NavigationStack {
            ScrollViewReader { proxy in
                List {
                    if let first = store.rows.first {
                        if let problem = store.problem {
                            Button(problem + " Retry") { Task { await reload() } }
                        }
                        HStack {
                            Button("Play", systemImage: "play.fill") { play(first) }
                                .primaryAction().controlSize(.large)
                            Spacer()
                            Text(store.total == 1 ? "1 song" : "\(store.total.formatted()) songs")
                                .font(.subheadline).foregroundStyle(.secondary)
                        }.listRowSeparator(.hidden)
                        ForEach(store.rows, id: \.id) { song in
                            row(song)
                        }.musicRow()
                        if store.more && store.problem != nil {
                            Button("Try Again") { Task { await reload() } }
                        } else if store.more {
                            ProgressView("Loading songs…").task(id: store.rows.count) {
                                while store.loading && !Task.isCancelled {
                                    try? await Task.sleep(for: .milliseconds(80))
                                }
                                if !Task.isCancelled { await store.next() }
                            }
                        }
                    }
                }
                .listStyle(.plain)
                .overlay(alignment: .trailing) {
                    if indexed {
                        AlphabetIndex(store: store) { proxy.scrollTo($0, anchor: .top) }
                    }
                }
                .overlay {
                    ListState(
                        isLoaded: store.loaded && (!store.rows.isEmpty || store.problem == nil),
                        isEmpty: store.rows.isEmpty, problem: store.problem, retry: reload
                    ) {
                        if !query.text.isEmpty {
                            ContentUnavailableView.search(text: query.text)
                        } else {
                            EmptySongs { importing = true }
                        }
                    }
                }
                .navigationTitle("Songs")
                .toolbar {
                    ToolbarItem(placement: .topBarLeading) { SettingsGear() }
                    ToolbarItemGroup(placement: .primaryAction) {
                        Menu("Sort", systemImage: "arrow.up.arrow.down") {
                            Picker("Sort By", selection: $sort) {
                                Text("Recently Added").tag(SongSort.recentlyAdded.rawValue)
                                Text("Title").tag(SongSort.title.rawValue)
                                Text("Artist").tag(SongSort.artist.rawValue)
                            }
                        }
                        if !store.rows.isEmpty || !text.isEmpty {
                            Button("Add from Apple Music", systemImage: "plus") { importing = true }
                        }
                    }
                }
                .searchable(text: $text, prompt: "Find in Songs")
                .autocorrectionDisabled()
                .refreshable { await reload() }
                .task(id: phase == .active ? query : nil) {
                    guard phase == .active else { return }
                    if query.text != store.view.text {
                        guard (try? await Task.sleep(for: .milliseconds(240))) != nil else { return }
                    }
                    await reload()
                }
            }
            .sheet(isPresented: $importing, onDismiss: { Task { await reload() } }) {
                ImportSongsView(session: session)
            }
            .sheet(isPresented: Binding(get: { adding != nil }, set: { if !$0 { adding = nil } })) {
                if let adding { PlaylistDestination(song: adding, session: session) }
            }
            .failureAlert(Text(verbatim: title), $info)
        }
    }

    private var indexed: Bool { store.view.sort != .recentlyAdded && store.total > 20 }

    private func reload() async { await store.reload(query) }

    private func row(_ song: Song) -> some View {
        Button {
            play(song)
        } label: {
            SongRow(song: song, linkedProvider: .appleMusic).padding(.trailing, indexed ? 15 : 0)
        }
        .buttonStyle(.plain)
        .contextMenu {
            Button("Play", systemImage: "play.fill") { play(song) }
            Button("Add to Playlist", systemImage: "text.badge.plus") { adding = song }
            Button("Show Playlists", systemImage: "music.note.list") { details(song) }
            removeButton(song)
        }
        .swipeActions(allowsFullSwipe: false) { removeButton(song) }
        .swipeActions(edge: .leading) {
            Button("Add to Playlist", systemImage: "text.badge.plus") { adding = song }.tint(.accentColor)
        }
    }

    private func play(_ song: Song) {
        let view = store.view
        let client = session.client
        session.playback.start(song) { () throws(HubError) in try await client.play(view, from: song.id) }
    }

    private func details(_ song: Song) {
        Task {
            do {
                let names = try await session.client.details(song.id).playlists.map(\.name)
                title = song.title
                info = names.isEmpty ? "Not in any playlists." : names.joined(separator: "\n")
            } catch {
                title = "Playlists"
                info = session.errors.handle(error, during: "Finding playlists").sentence
            }
        }
    }

    private func removeButton(_ song: Song) -> some View {
        Button("Remove from Library", systemImage: "trash", role: .destructive) {
            Task {
                do {
                    try await session.client.removeSong(song.id)
                    store.mark(song.id, kept: false)
                    await reload()
                } catch {
                    title = "Song not removed"
                    var failure = HubError(error)
                    if failure.reason == .hub(.notReady) {
                        do { failure.explainRemoval(try await session.client.details(song.id).playlists.map(\.name)) }
                        catch { session.errors.handle(error, during: "Finding playlists") }
                    }
                    info = session.errors.handle(failure, during: "Removing a song").sentence
                }
            }
        }
    }
}

private struct AlphabetIndex: View {
    let store: SongStore
    let scroll: (String) -> Void
    @State private var target: Int?
    @State private var jump = 0
    @State private var destination: String?
    private let letters = Array("ABCDEFGHIJKLMNOPQRSTUVWXYZ")

    var body: some View {
        GeometryReader { geo in
            VStack(spacing: 0) {
                ForEach(letters, id: \.self) { letter in
                    Text(String(letter)).font(.system(size: 11, weight: .semibold))
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                }
            }.foregroundStyle(.tint).contentShape(.rect)
                .gesture(
                    DragGesture(minimumDistance: 0).onChanged { value in
                        let next = max(0, min(25, Int(value.location.y * 26 / max(1, geo.size.height))))
                        if next != target || value.translation == .zero {
                            target = next
                            jump += 1
                        }
                    })
        }
        .frame(width: 26).frame(maxHeight: 455)
        .accessibilityElement().accessibilityLabel("Alphabetical index")
        .accessibilityValue(String(letters[target ?? 0]))
        .accessibilityAdjustableAction { direction in
            target = min(25, max(0, (target ?? 0) + (direction == .increment ? 1 : -1)))
            jump += 1
        }
        .onChange(of: destination) { _, id in
            guard let id else { return }
            scroll(id)
            destination = nil
        }
        .onChange(of: store.view) { _, _ in target = nil }
        .task(id: jump) {
            guard let target else { return }
            let view = store.view
            let letter = String(letters[target])
            var restarts = 0
            while !Task.isCancelled && store.view == view {
                if let row = store.rows.first(where: {
                    let name = view.sort == .artist ? $0.artist : $0.title
                    return SongIndex.initial(name) >= letter
                }) {
                    destination = row.id
                    return
                }
                guard store.more, store.problem == nil else {
                    if let last = store.rows.last { destination = last.id }
                    return
                }
                if store.loading {
                    try? await Task.sleep(for: .milliseconds(80))
                } else {
                    let count = store.rows.count
                    await store.next()
                    if store.rows.count <= count {
                        restarts += 1
                        if restarts > 2 { return }
                    }
                }
            }
        }
    }
}
