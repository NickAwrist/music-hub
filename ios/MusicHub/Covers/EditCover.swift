import PhotosUI
import SwiftUI

struct EditCover: View {
    let playlist: Playlist
    let session: HubSession
    @Binding var choice: CoverChoice?
    @State private var photos = false
    @State private var selection: PhotosPickerItem?
    @State private var crop: UIImage?
    @State private var songs = false
    @State private var problem: String?
    @State private var loading = false

    private var distinct: [PlaylistEntry] {
        var keys = Set<String>()
        return playlist.entries.filter { entry in
            guard let url = entry.song.artworkURL else { return false }
            return keys.insert(url.coverKey).inserted
        }
    }

    private func selected(_ song: Song) -> Bool {
        if let choice { return choice == .songID(song.id) }
        return playlist.cover.songID == song.id
    }

    var body: some View {
        Menu {
            Button("Choose Photo", systemImage: "photo") { photos = true }
            Button("Use a Song’s Cover", systemImage: "music.note") { songs = true }
                .disabled(!playlist.entries.contains { $0.song.artworkURL != nil })
            Button("Automatic", systemImage: "square.grid.2x2") { choice = .automatic(true) }
        } label: {
            Color.clear.contentShape(.rect)
                .overlay(alignment: .bottom) {
                    Group {
                        if loading {
                            ProgressView().accessibilityLabel("Loading photo")
                        } else {
                            Label("Edit Cover", systemImage: "camera.fill").font(.subheadline.bold())
                        }
                    }.padding(10).foregroundStyle(.white).background(.black.opacity(0.72), in: .capsule).padding(10)
                }
        }.buttonStyle(.plain).background { PlaylistArtwork(playlist: playlist, choice: choice) }.disabled(loading)
            .photosPicker(isPresented: $photos, selection: $selection, matching: .images)
            .task(id: selection) {
                guard let selection else { return }
                loading = true
                defer {
                    loading = false
                    self.selection = nil
                }
                do {
                    guard let data = try await selection.loadTransferable(type: Data.self),
                        let image = await CoverImage.thumbnail(data)
                    else { throw HubError(.photoUnavailable) }
                    if !Task.isCancelled { crop = image }
                } catch {
                    if !Task.isCancelled {
                        problem = session.errors.handle(HubError(.photoUnavailable, cause: error), during: "Opening photo").sentence
                    }
                }
            }
            .sheet(isPresented: Binding(get: { crop != nil }, set: { if !$0 { crop = nil } })) {
                if let crop {
                    CropCover(image: crop, errors: session.errors) { choice = .image($0) }
                }
            }
            .sheet(isPresented: $songs) {
                NavigationStack {
                    ScrollView {
                        LazyVGrid(columns: [GridItem(.adaptive(minimum: 104), spacing: 10)], spacing: 10) {
                            ForEach(distinct, id: \.id) { entry in
                                if let url = entry.song.artworkURL {
                                    Button {
                                        choice = .songID(entry.song.id)
                                        songs = false
                                    } label: {
                                        ArtworkView(source: .remote(url))
                                            .overlay(alignment: .bottomTrailing) {
                                                if selected(entry.song) {
                                                    Image(systemName: "checkmark.circle.fill").font(.title)
                                                        .foregroundStyle(.white, .indigo).padding(6)
                                                        .accessibilityHidden(true)
                                                }
                                            }
                                    }.accessibilityLabel(entry.song.title).accessibilityAddTraits(
                                        selected(entry.song) ? .isSelected : [])
                                }
                            }
                        }.padding()
                    }.navigationTitle("Song Covers").toolbar { Button("Cancel") { songs = false } }
                }
            }
            .failureAlert("Photo unavailable", $problem)
    }
}
