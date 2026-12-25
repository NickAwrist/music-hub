import SwiftUI

struct PlaylistPicker: View {
    let session: HubSession
    @Environment(AppModel.self) private var model
    @State private var importingSongs = false
    @State private var selected: Set<String> = []
    @State private var playlists: [LibraryPlaylist]?
    @State private var problem: String?
    @State private var importing = false
    @State private var completed = 0
    @State private var total = 0
    @ScaledMetric private var edge: CGFloat = 148

    var body: some View {
        VStack(alignment: .leading, spacing: 18) {
            SceneTitle("Bring Your Playlists").awakeDuringImport(importing)
            if let playlists {
                if playlists.isEmpty {
                    Text("No more playlists to import.")
                } else {
                    ScrollView(.horizontal) {
                        LazyHStack(alignment: .top, spacing: 14) {
                            ForEach(playlists, id: \.externalID) { playlist in
                                choice(playlist)
                            }
                        }
                    }.scrollIndicators(.hidden).scrollClipDisabled().disabled(importing)
                }
            } else if problem == nil {
                ProgressView("Reading Apple Music…")
            }
            if let problem {
                Text(problem).font(.callout)
                if playlists == nil { Button("Try Again") { Task { await load() } }.sceneLink() }
            }
            if importing {
                ProgressView("Adding \(completed + 1) of \(total)", value: Double(completed), total: Double(total))
            } else {
                if playlists?.isEmpty == false {
                    if selected.isEmpty {
                        Text("Tap a cover to select a playlist.").font(.body).frame(minHeight: 57)
                    } else {
                        SceneButton(selected.count == 1 ? "Add 1 Playlist" : "Add \(selected.count) Playlists") {
                            total = selected.count
                            completed = 0
                            importing = true
                        }
                    }
                }
                HStack {
                    Button("Skip") { model.step = .locked }.sceneLink()
                    Spacer()
                    if session.songs.supported == true {
                        Button("Add Individual Songs") { importingSongs = true }.sceneLink()
                    }
                }
            }
        }
        .sheet(isPresented: $importingSongs) { ImportSongsView(session: session) }
        .task { await load() }
        .task(id: importing) { if importing { await addSelected() } }
    }

    private func choice(_ playlist: LibraryPlaylist) -> some View {
        let id = playlist.externalID
        let chosen = selected.contains(id)
        return Button {
            if chosen { selected.remove(id) } else { selected.insert(id) }
        } label: {
            VStack(alignment: .leading, spacing: 7) {
                LibraryCover(id: id, session: session, size: edge)
                    .overlay(alignment: .bottomTrailing) {
                        Image(systemName: chosen ? "checkmark.circle.fill" : "circle")
                            .font(.title).symbolRenderingMode(.palette).foregroundStyle(.white, Color.accentColor)
                            .background(.black.opacity(0.35), in: .circle).padding(8).accessibilityHidden(true)
                    }
                Text(playlist.name).font(.headline).lineLimit(1).multilineTextAlignment(.leading)
                Text("\(playlist.songCount) songs").font(.subheadline).foregroundStyle(.secondary)
            }.frame(width: edge, alignment: .leading)
        }.buttonStyle(.plain).accessibilityAddTraits(chosen ? .isSelected : [])
    }

    private func load() async {
        problem = nil
        do {
            await session.playlists.refresh()
            let all = try await session.library.list()
            guard !Task.isCancelled else { return }
            playlists = all.filter { session.playlists.playlist(linkedTo: $0.externalID) == nil }
            if playlists?.isEmpty == true && session.songs.supported == false { model.step = .locked }
        } catch {
            if !Task.isCancelled {
                problem = session.errors.handle(error, during: "Reading Apple Music playlists").sentence
            }
        }
    }

    private func addSelected() async {
        guard let choices = playlists else { return }
        problem = nil
        defer { importing = false }
        for item in choices where selected.contains(item.externalID) {
            do {
                try Task.checkCancellation()
                let playlist = try await session.playlists.importPlaylist(item.externalID)
                try Task.checkCancellation()
                selected.remove(item.externalID)
                playlists?.removeAll { $0.externalID == item.externalID }
                await session.restoreArtwork(playlist)
                completed += 1
            } catch {
                if !Task.isCancelled {
                    problem = session.errors.handle(error, during: "Importing \(item.name)").sentence
                }
                return
            }
        }
        if !Task.isCancelled { model.step = .locked }
    }
}
