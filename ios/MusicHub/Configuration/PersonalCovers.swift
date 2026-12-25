import SwiftUI

struct PersonalCovers: Sendable {
    struct Record: Sendable {
        let title: String
        let artist: String
        let image: UIImage
    }

    private(set) var records: [Record] = []
    private(set) var unillustrated: (title: String, artist: String)?
    private var albums = Set<String>()
    var full: Bool { records.count == 35 }
    var sample: Record? { records.first { !$0.title.isEmpty && $0.title.count <= 22 } ?? records.first }

    mutating func rememberSong(title: String, artist: String) {
        if unillustrated == nil && !title.isEmpty { unillustrated = (title, artist) }
    }

    // Claim an album only after decoding. Another track may have a working image.
    mutating func add(album: String, title: String, artist: String, image: () -> UIImage?) {
        rememberSong(title: title, artist: artist)
        guard !full, wants(album), let cover = image() else { return }
        albums.insert(album.lowercased())
        records.append(Record(title: title, artist: artist, image: cover))
    }

    func wants(_ album: String) -> Bool { album.isEmpty || !albums.contains(album.lowercased()) }

    func tile(_ row: Int, _ column: Int) -> Record? {
        let count = records.count
        guard count > 0 else { return nil }
        // Stagger narrow sets so identical sleeves never share an edge (unless there's just one).
        let stride = count < 10 ? max(1, count / 2) : 5
        return records[(row * stride + column) % count]
    }

    @MainActor mutating func load(_ song: Song, source: ArtworkSource?, pairing: Pairing?, errors: ErrorHandler) async {
        rememberSong(title: song.title, artist: song.artist)
        guard !full, wants(song.album), let source, !Task.isCancelled else { return }
        do {
            let image = try await ArtworkLoader.shared.load(source, pixels: 240, pairing: pairing)
            add(album: song.album, title: song.title, artist: song.artist) { image }
        } catch {
            if !Task.isCancelled { errors.handle(error, during: "Loading album artwork") }
        }
    }
}

extension PersonalCovers {
    @MainActor static func choose(
        authorized: Bool, phone: () async -> Self, server: () async -> Self
    ) async -> Self {
        let local = authorized ? await phone() : Self()
        if !local.records.isEmpty || Task.isCancelled { return local }
        let remote = await server()
        return remote.records.isEmpty && local.unillustrated != nil ? local : remote
    }
}

extension AppModel {
    func personalCovers() async -> PersonalCovers {
        let errors = ErrorHandler(log: log)
        return await PersonalCovers.choose(authorized: hasMusic) {
            do { return try await phoneCovers(errors) } catch {
                if !Task.isCancelled { errors.handle(error, during: "Reading album covers") }
                return PersonalCovers()
            }
        } server: {
            guard let session else { return PersonalCovers() }
            return await serverCovers(session, errors: errors)
        }
    }

    private func serverCovers(_ session: HubSession, errors: ErrorHandler) async -> PersonalCovers {
        var covers = PersonalCovers()
        do {
            let lists = try await session.client.playlists()
            var seen = Set<String>()
            for playlist in lists {
                for entry in playlist.entries where seen.insert(entry.song.id).inserted {
                    if covers.full || Task.isCancelled { return covers }
                    await covers.load(
                        entry.song, source: session.artwork.source(for: entry.song), pairing: pairing, errors: errors)
                }
            }
        } catch {
            if !Task.isCancelled { errors.handle(error, during: "Reading playlist covers") }
        }
        do {
            let view = SongView.with { $0.sort = .recentlyAdded }
            var offset = 0
            var revision: Int64?
            var retries = 0
            let playlists = covers
            while !covers.full && !Task.isCancelled, let page = try await session.client.page(view, offset: offset) {
                if let previous = revision, previous != page.revision {
                    guard retries < 3 else { break }
                    retries += 1
                    offset = 0
                    revision = nil
                    covers = playlists
                    continue
                }
                revision = page.revision
                for song in page.songs {
                    if covers.full || Task.isCancelled { return covers }
                    await covers.load(song, source: session.artwork.source(for: song), pairing: pairing, errors: errors)
                }
                offset += page.songs.count
                if page.songs.isEmpty || offset >= Int(page.totalCount) { break }
            }
        } catch {
            if !Task.isCancelled { errors.handle(error, during: "Reading song covers") }
        }
        return covers
    }
}

extension View {
    func personalArtwork(_ covers: Binding<PersonalCovers>) -> some View {
        modifier(LoadCovers(covers: covers))
    }
}

private struct LoadCovers: ViewModifier {
    @Binding var covers: PersonalCovers
    @Environment(AppModel.self) private var model
    @Environment(\.scenePhase) private var phase

    private struct Context: Equatable {
        let authorized: Bool
        let session: ObjectIdentifier?
    }

    func body(content: Content) -> some View {
        let context = Context(authorized: model.hasMusic, session: model.session.map(ObjectIdentifier.init))
        content.task(id: phase == .active ? context : nil) {
            guard phase == .active else { return }
            let result = await model.personalCovers()
            if !Task.isCancelled { covers = result }
        }.onChange(of: context) { old, new in
            if !new.authorized || old.session != nil && old.session != new.session { covers = PersonalCovers() }
        }
    }
}
