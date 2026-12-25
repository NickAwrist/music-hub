import SwiftUI

struct EmptySongs: View {
    let add: () -> Void
    @State private var covers = PersonalCovers()
    @ScaledMetric private var width = 112
    var body: some View {
        ScrollView {
            VStack(spacing: 16) {
                ZStack {
                    ForEach(-1...1, id: \.self) { i in
                        Group {
                            if let record = covers.tile(0, i + 1) {
                                Image(uiImage: record.image).resizable().scaledToFill()
                            } else {
                                Sleeve(index: i + 5)
                            }
                        }.frame(width: width, height: width)
                            .clipShape(.rect(cornerRadius: 10))
                            .shadow(color: .black.opacity(0.18), radius: 8, y: 6)
                            .rotationEffect(.degrees(Double(i) * 13))
                            .offset(x: CGFloat(i) * width * 0.7, y: i == 0 ? -12 : 0)
                            .zIndex(i == 0 ? 1 : 0)
                    }
                }.padding(.vertical, 28).accessibilityHidden(true)
                Text("No songs yet").font(.title.bold())
                Text("Keep songs here, with or without a playlist.").foregroundStyle(.secondary)
                Button("Add from Apple Music", action: add).primaryAction().controlSize(.large)
            }.multilineTextAlignment(.center).padding().frame(maxWidth: .infinity)
        }.personalArtwork($covers).defaultScrollAnchor(.center, for: .alignment).scrollBounceBehavior(.basedOnSize)
    }
}

struct KeepButton: View {
    let song: Song
    let session: HubSession
    @State private var saving = false
    @State private var problem: String?
    var body: some View {
        let kept = session.songs.contains(song)
        Button {
            guard !kept && !saving else { return }
            saving = true
            Task {
                defer { saving = false }
                do {
                    let saved = try await session.client.keep(song.id)
                    session.songs.mark(saved.id, kept: true)
                    session.songs.mark(song.id, kept: true)
                } catch { problem = session.errors.handle(error, during: "Adding to Songs").sentence }
            }
        } label: {
            if saving {
                ProgressView().accessibilityLabel("Adding song")
            } else {
                Label(kept ? "In Songs" : "Add to Songs", systemImage: kept ? "checkmark.circle.fill" : "plus.circle")
                    .font(.title3).frame(minWidth: 36, minHeight: 36)
            }
        }.allowsHitTesting(!saving && !kept).failureAlert("Song not added", $problem)
    }
}

struct PlaylistDestination: View {
    let song: Song
    let session: HubSession
    @Environment(\.dismiss) private var dismiss
    @State private var problem: String?
    @State private var saving = false
    @State private var name = ""
    @State private var naming = false
    var body: some View {
        NavigationStack {
            List {
                Button("New Playlist", systemImage: "plus") { naming = true }
                ForEach(session.playlists.playlists ?? [], id: \.id) { list in
                    Button {
                        add(list)
                    } label: {
                        PlaylistRow(
                            name: list.name, songs: list.entries.count,
                            provider: list.hasLink ? list.link.provider : nil
                        ) {
                            PlaylistCover(songs: list.entries.map(\.song), custom: list.cover.url)
                        }
                    }.buttonStyle(.plain)
                }.musicRow(coverWidth: 56)
            }.disabled(saving)
                .navigationTitle("Add to Playlist").navigationBarTitleDisplayMode(.inline)
                .toolbar { Button("Cancel") { dismiss() } }
                .nameAlert("New Playlist", isPresented: $naming, name: $name, confirm: "Create") { _ in add(nil) }
                .failureAlert("Song not added", $problem)
                .task { await session.playlists.refresh() }
        }
    }

    private func add(_ playlist: Playlist?) {
        saving = true
        Task {
            defer { saving = false }
            do {
                let id: String
                if let playlist { id = playlist.id } else { id = try await session.playlists.create(named: name).id }
                try await session.playlists.add(song, to: id)
                session.songs.mark(song.id, kept: true)
                dismiss()
            } catch { problem = session.errors.handle(error, during: "Adding to playlist").sentence }
        }
    }
}
