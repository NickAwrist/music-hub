#if DEBUG && targetEnvironment(simulator)
    import SwiftUI

    actor DemoLibrary: LibraryPlaylists {
        nonisolated let provider = Provider.appleMusic
        private let hub: any HubMusic
        private let collections = [
            ("Studio Ghibli", "Joe Hisaishi"),
            ("Violin", "Hilary Hahn Bach"),
            ("Piano", "Ludovico Einaudi"),
            ("Film Scores", "Hans Zimmer"),
            ("Cello", "Yo-Yo Ma"),
            ("Orchestra", "Beethoven Symphony"),
        ]
        private var items: [String: [LibraryTrack]] = [:]

        init(hub: any HubMusic) { self.hub = hub }

        @MainActor static func draw(_ index: Int) -> UIImage? {
            ImageRenderer(content: Sleeve(index: index).frame(width: 380, height: 380)).uiImage
        }

        func allTracks() async throws -> [LibraryTrack] {
            var tracks: [LibraryTrack] = []
            for (_, query) in collections {
                try Task.checkCancellation()
                tracks += try await self.tracks(query)
            }
            // Uploads with distinct persistent IDs exercise the real paging and import calls.
            let names = [
                "Adagio", "Ballade", "Concerto", "Divertimento", "Elegy", "Fantasia", "Gavotte", "Intermezzo",
                "Lullaby", "Nocturne", "Overture", "Prelude", "Rondo", "Sonata", "Toccata", "Waltz",
            ]
            let artists = [
                "Aria Quartet", "Berg Trio", "Chamber Players", "Dawn Ensemble", "Evelyn Liu", "Fiona Bell",
                "Glen Strings", "Hana Park", "Isla Moon", "James Hill", "Kai Ito", "Luca Stein", "Mira Chen",
                "Nadia Reed", "Opal Duo", "Paul Wood", "Quinn Hall", "Rina Sato", "Sofia Ross", "Thomas King",
                "Una Frost", "Vera Yu", "Will Rose", "Xavier Roy", "Yuki Mori", "Zoe Lane",
            ]
            for i in 0..<3200 {
                let id = UInt64(50000 + i)
                let metadata = LibrarySong.with {
                    $0.title = "\(names[i % names.count]) No. \(1 + i / names.count)"
                    $0.artist = artists[i % artists.count]
                    $0.album = "Concert recordings · Vol. \(1 + i / 16)"
                    $0.durationMs = Int64(120 + i % 270) * 1000
                    $0.libraryID = String(id)
                    $0.addedAt = .init(date: Date(timeIntervalSince1970: Double(1_650_000_000 - i * 3600)))
                }
                tracks.append(LibraryTrack(itemID: id, metadata: metadata, hasArtwork: i % 37 != 0))
            }
            return tracks
        }

        func list() async throws -> [LibraryPlaylist] {
            collections.map { name, query in
                .with {
                    $0.name = name
                    $0.externalID = query
                    $0.songCount = Int32(items[query]?.count ?? 8)
                }
            }
        }

        func tracks(_ id: String) async throws -> [LibraryTrack] {
            if let cached = items[id] { return cached }
            guard let group = collections.firstIndex(where: { $0.1 == id }) else { throw HubError(.notInLibrary) }
            let results = try await hub.searchSongs(id)
            var tracks: [LibraryTrack] = []
            for (index, song) in results.prefix(8).enumerated() {
                let itemID = UInt64((group + 1) * 100 + index)
                let url = index == 6 ? nil : song.artworkURL
                if let url { await LibraryImages.shared.register(url, for: itemID) }
                let metadata = LibrarySong.with {
                    $0.libraryID = String(itemID)
                    $0.addedAt = .init(date: Date(timeIntervalSince1970: Double(1_750_000_000 - Int(itemID) * 3600)))
                    if index != 2 && index != 6 { $0.catalogID = song.sources.first?.externalID ?? "" }
                    $0.title = song.title
                    $0.artist = song.artist
                    $0.album = song.album
                    $0.durationMs = song.durationMs
                }
                tracks.append(LibraryTrack(itemID: itemID, metadata: metadata, hasArtwork: url != nil))
            }
            items[id] = tracks
            return tracks
        }

        func read(_ externalID: String) async throws -> LibraryPlaylistContents {
            guard let playlist = try await list().first(where: { $0.externalID == externalID }) else {
                throw HubError(.notInLibrary)
            }
            let tracks = try await tracks(externalID)
            return .with {
                $0.playlist = playlist
                $0.complete = true
                $0.songs = tracks.map(\.metadata)
            }
        }

        // Before pairing there is no hub to supply the simulator's mock library.
        static func samples() async throws -> [LibraryTrack] {
            struct Page: Decodable {
                struct Item: Decodable {
                    let artworkUrl100: URL
                    let collectionName: String?
                    let trackName: String
                    let artistName: String
                }
                let results: [Item]
            }
            var samples: [LibraryTrack] = []
            var seen = Set<URL>()
            for term in ["Joe+Hisaishi", "Hans+Zimmer", "Ludovico+Einaudi"] {
                let url = URL(string: "https://itunes.apple.com/search?term=\(term)&entity=song&country=US&limit=50")!
                let (data, _) = try await URLSession.shared.data(from: url)
                let page = try JSONDecoder().decode(Page.self, from: data)
                for item in page.results where seen.insert(item.artworkUrl100).inserted {
                    let id = UInt64(10000 + samples.count)
                    await LibraryImages.shared.register(item.artworkUrl100, for: id)
                    samples.append(
                        LibraryTrack(
                            itemID: id,
                            metadata: .with {
                                $0.album = item.collectionName ?? ""
                                $0.title = item.trackName
                                $0.artist = item.artistName
                            }, hasArtwork: true))
                    if samples.count == 24 { return samples }
                }
                if samples.count >= 24 { break }
            }
            return samples
        }

        func create(name: String, catalogIDs: [String]) throws -> LibraryChange { throw HubError(.phoneUnsupported) }
        func add(_ catalogIDs: [String], to externalID: String) throws -> LibraryChange {
            throw HubError(.phoneUnsupported)
        }
    }
#endif
