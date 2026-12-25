import MediaPlayer

/// Reads, creates, and appends Apple Music playlists via MediaPlayer (which does not support removal, reordering, or renaming).
actor AppleMusicLibrary: LibraryPlaylists {
    nonisolated let provider = Provider.appleMusic

    func allTracks() throws -> [LibraryTrack] {
        try allowed()
        return (MPMediaQuery.songs().items ?? []).map(LibraryTrack.init)
    }

    func list() throws -> [LibraryPlaylist] {
        try allowed()
        return playlists().map(LibraryPlaylist.init)
    }

    func covers(_ externalID: String) async throws -> [ArtworkSource] {
        try allowed()
        var albums = Set<String>()
        var covers = [ArtworkSource]()
        for item in try playlist(externalID).items {
            try Task.checkCancellation()
            guard item.artwork != nil, albums.insert((item.albumTitle ?? "").lowercased()).inserted else { continue }
            covers.append(.library(item.persistentID))
            if covers.count == 4 { break }
        }
        return covers
    }

    func tracks(_ externalID: String) throws -> [LibraryTrack] {
        try allowed()
        return try playlist(externalID).items.map(LibraryTrack.init)
    }

    func samples() throws -> PersonalCovers {
        try allowed()
        var covers = PersonalCovers()
        var seen = Set<MPMediaEntityPersistentID>()
        var ranked: [(item: MPMediaItem, playlist: Bool, plays: Int, added: Date)] = []
        func collect(_ items: [MPMediaItem], playlist: Bool) throws {
            for item in items {
                try Task.checkCancellation()
                guard seen.insert(item.persistentID).inserted else { continue }
                ranked.append((item, playlist, item.playCount, item.dateAdded))
            }
        }
        for list in playlists() { try collect(list.items, playlist: true) }
        try collect(MPMediaQuery.songs().items ?? [], playlist: false)
        ranked.sort {
            if $0.playlist != $1.playlist { return $0.playlist }
            if $0.plays != $1.plays { return $0.plays > $1.plays }
            return $0.added > $1.added
        }
        for candidate in ranked {
            try Task.checkCancellation()
            let item = candidate.item
            if covers.unillustrated == nil { covers.rememberSong(title: item.title ?? "", artist: item.artist ?? "") }
            guard let art = item.artwork else { continue }
            let album = item.albumPersistentID == 0 ? item.albumTitle ?? "" : String(item.albumPersistentID)
            covers.add(album: album, title: item.title ?? "", artist: item.artist ?? "") {
                art.image(at: CGSize(width: 240, height: 240))
            }
            if covers.full { break }
        }
        return covers
    }

    func read(_ externalID: String) throws -> LibraryPlaylistContents {
        try allowed()
        return LibraryPlaylistContents(try playlist(externalID))
    }

    func create(name: String, catalogIDs: [String]) async throws -> LibraryChange {
        try allowed()
        let metadata = MPMediaPlaylistCreationMetadata(name: name)
        let created: Result<String, HubError> = await withCheckedContinuation { continuation in
            MPMediaLibrary.default().getPlaylist(with: UUID(), creationMetadata: metadata) { playlist, error in
                if let playlist {
                    continuation.resume(returning: .success(String(playlist.persistentID)))
                } else {
                    continuation.resume(returning: .failure(
                        error.map(HubError.init(appleMusic:)) ?? HubError(.appleMusic, detail: "no playlist")))
                }
            }
        }
        let id = try created.get()
        try await waitUntilListed(id)
        do {
            return try await add(catalogIDs, to: id)
        } catch {
            if error is CancellationError { throw error }
            let failure = (error as? HubError) ?? HubError(appleMusic: error)
            // Return the created playlist so the server does not create a duplicate on retry.
            return LibraryChange(
                contents: LibraryPlaylistContents(try playlist(id)),
                note: "The playlist was made, but no song could be added. \(await ErrorHandler.decide(failure).sentence ?? "")")
        }
    }

    /// Polls briefly because MediaPlayer queries can lag behind playlist creation.
    private func waitUntilListed(_ externalID: String) async throws {
        for _ in 0..<10 where !playlists().contains(where: { String($0.persistentID) == externalID }) {
            try await Task.sleep(for: .milliseconds(500))
        }
    }

    func add(_ catalogIDs: [String], to externalID: String) async throws -> LibraryChange {
        try allowed()
        let before = try playlist(externalID).items.count
        var firstError: HubError?
        var added: [String] = []
        // Add sequentially to preserve playlist order.
        for id in catalogIDs {
            let playlist = try playlist(externalID)
            let error = await withCheckedContinuation { continuation in
                playlist.addItem(withProductID: id) { continuation.resume(returning: $0.map(HubError.init(appleMusic:))) }
            }
            if let error { firstError = firstError ?? error } else { added.append(id) }
        }
        if added.isEmpty, let firstError { throw firstError }
        let missing = catalogIDs.count - added.count
        return LibraryChange(
            contents: try await readBack(externalID, expecting: added, after: before),
            note: await Self.addNote(missing: missing, total: catalogIDs.count, error: firstError))
    }

    @MainActor static func addNote(missing: Int, total: Int, error: HubError?) -> String {
        guard missing > 0 else { return "" }
        let reason = error.flatMap { ErrorHandler.decide($0).sentence }
        return ["\(missing) of \(total) songs could not be added.", reason].compactMap { $0 }.joined(separator: " ")
    }

    /// Polls briefly until newly added tracks appear in MediaPlayer, marking the read incomplete if they do not.
    private func readBack(
        _ externalID: String, expecting added: [String], after before: Int
    ) async throws -> LibraryPlaylistContents {
        var contents = LibraryPlaylistContents(try playlist(externalID))
        for _ in 0..<10 where !contents.shows(added, after: before) {
            try await Task.sleep(for: .milliseconds(500))
            contents = LibraryPlaylistContents(try playlist(externalID))
        }
        contents.complete = contents.complete && contents.shows(added, after: before)
        return contents
    }

    private func allowed() throws {
        guard MPMediaLibrary.authorizationStatus() == .authorized else {
            throw HubError(.musicNotAllowed)
        }
    }

    private func playlists() -> [MPMediaPlaylist] {
        let collections = MPMediaQuery.playlists().collections ?? []
        return collections.compactMap { $0 as? MPMediaPlaylist }
    }

    private func playlist(_ externalID: String) throws -> MPMediaPlaylist {
        guard let playlist = playlists().first(where: { String($0.persistentID) == externalID }) else {
            throw HubError(.notInLibrary)
        }
        return playlist
    }
}

extension LibraryPlaylistContents {
    /// Checks track count rather than exact IDs because Apple Music may substitute a sibling catalog ID.
    fileprivate func shows(_ added: [String], after before: Int) -> Bool {
        songs.count >= before + added.count
    }

    fileprivate init(_ playlist: MPMediaPlaylist) {
        self.init()
        self.playlist = LibraryPlaylist(playlist)
        songs = playlist.items.map(LibrarySong.init)
        complete = playlist.count == songs.count
    }
}

private extension LibraryPlaylist {
    init(_ playlist: MPMediaPlaylist) {
        self.init()
        externalID = String(playlist.persistentID)
        name = playlist.name ?? ""
        songCount = Int32(clamping: playlist.count)
    }
}

private extension LibraryTrack {
    init(_ item: MPMediaItem) {
        self.init(itemID: item.persistentID, metadata: LibrarySong(item), hasArtwork: item.artwork != nil)
    }
}

private extension LibrarySong {
    init(_ item: MPMediaItem) {
        self = .with {
            $0.libraryID = String(item.persistentID)
            $0.addedAt = .init(date: item.dateAdded)
            $0.catalogID = item.catalogID ?? ""
            $0.title = item.title ?? ""
            $0.artist = item.artist ?? ""
            $0.album = item.albumTitle ?? ""
            $0.durationMs = Int64(item.playbackDuration * 1000)
        }
    }
}
