import Foundation
import Testing
import UIKit

@testable import MusicHub

@MainActor
struct SongLibraryTests {
    private let errors = ErrorHandler(
        log: ConnectionLog(file: URL.temporaryDirectory.appending(path: UUID().uuidString)))

    @Test func restartsPagingWhenRevisionChanges() async {
        var offsets: [Int] = []
        let store = SongStore(errors: errors) { _, offset in
            offsets.append(offset)
            return .with {
                $0.totalCount = 2
                $0.revision = offsets.count == 1 ? 7 : 8
                $0.songs = [.with { $0.id = offsets.count == 1 ? "gone" : "song-\(offset)" }]
            }
        }
        await store.reload()
        await store.next()
        #expect(store.rows.map(\.id) == ["song-0", "song-1"])
        #expect(offsets == [0, 1, 0, 1])
    }

    @Test func reconnectRetriesTheRequestedOrderAndFilter() async {
        var attempts = 0
        let store = SongStore(errors: errors) { (_, _) throws(HubError) in
            attempts += 1
            if attempts == 2 { throw HubError(.hubUnreachable) }
            return SongPage()
        }
        await store.reload()
        let query = SongView.with {
            $0.sort = .artist
            $0.text = "piano"
        }
        await store.reload(query)
        #expect(store.problem != nil)
        await store.reload()
        #expect(store.view == query)
        #expect(store.problem == nil)
    }

    @Test func refreshKeepsTheScrolledRange() async {
        var revision: Int64 = 1
        let store = SongStore(errors: errors) { _, offset in
            .with {
                $0.totalCount = 4
                $0.revision = revision
                $0.songs = [.with { $0.id = String(offset) }]
            }
        }
        await store.reload()
        await store.next()
        revision += 1
        await store.reload()
        #expect(store.rows.count == 2)
        revision += 1
        await store.next()
        #expect(store.rows.count == 3)
    }

    @Test func olderServerHidesSongsWithoutAPairingError() async {
        let store = SongStore(errors: errors) { _, _ in nil }
        await store.reload()
        #expect(store.supported == false)
        #expect(store.problem == nil)
    }

    @Test func removalRefusalKeepsPlaylistNames() {
        var error = HubError(.notReady)
        error.explainRemoval(["Violin"])
        #expect(ErrorHandler.decide(error).sentence == "This song is in Violin. Remove it from that playlist first.")
        error.explainRemoval(["Violin", "Piano"])
        #expect(error.said.contains("Violin and Piano"))
        #expect(error.said.hasSuffix("those playlists first."))
    }

    @Test func catalogPendingArtworkStaysOnPhone() {
        var song = Song.with { $0.id = "upload" }
        #expect(song.needsPhoneCover)
        song.sources = [
            .with {
                $0.externalID = "123"
                $0.provider = .appleMusic
            }
        ]
        let art = LibraryArtwork()
        art.remember(song, item: 97)
        #expect(!song.needsPhoneCover)
        #expect(art.source(for: song) == .library(97))
        song.coverURL = "/covers/saved.jpg"
        song.sources = []
        #expect(!song.needsPhoneCover)
        #expect(art.source(for: song) == .remote(URL(string: song.coverURL)!))
    }

    @Test func indexUsesFoldedInitial() {
        for (text, letter) in [("‘[Été]’", "E"), ("(Łódź)", "L"), ("＋ Piano", "A"), ("...Ｆ", "F"), ("“Ø”", "O")] {
            #expect(SongIndex.initial(text) == letter)
        }
    }

    @Test func filteredSelectionDoesNotLoseHiddenSongs() async {
        let rows = ["Piano", "Concerto", "Piano II"].enumerated().map { id, title in
            LibraryTrack(itemID: UInt64(id), metadata: .with { $0.title = title }, hasArtwork: false)
        }
        let selection = ImportSelection()
        await selection.filter(rows, text: "")
        selection.toggle(1)
        await selection.filter(rows, text: "Piano")
        await selection.toggleAll()
        #expect(selection.all && selection.selected.count == 3)
        await selection.toggleAll()
        #expect(selection.selected == [1])
    }

    @Test func coverFailureDoesNotBlockOrRepeatRemovals() async {
        var list = Playlist.with { $0.entries = [.with { $0.id = "entry" }] }
        var draft = PlaylistDraft(list)
        draft.remove([0])
        draft.cover = .automatic(true)
        let errors = await draft.save(current: { list }) { _ in
            list.revision += 1
        } upload: { _ throws(HubError) in
            throw HubError(.hubUnreachable)
        }
        #expect(errors.count == 1 && draft.edits.isEmpty && draft.cover != nil)
        let retry = await draft.save(current: { list }) { _ in
            Issue.record("replayed removal")
        } upload: { _ in
            list.revision += 1
        }
        #expect(retry.isEmpty && draft.cover == nil)
    }

    @Test func staleOrDeletedDraftDoesNotSendChanges() async {
        var list = Playlist.with { $0.entries = [.with { $0.id = "entry" }] }
        var draft = PlaylistDraft(list)
        draft.remove([0])
        draft.cover = .automatic(true)
        list.revision += 1
        for current in [list, nil] {
            let failures = await draft.save(current: { current }) { _ in
                Issue.record("sent stale edit")
            } upload: { _ in
                Issue.record("sent stale cover")
            }
            #expect(failures == [HubError(.playlistChanged)])
        }
    }

    @Test func cameraAccessRestoredDuringManualEntryDoesNotDismissScanFailures() {
        var scanner = ScannerState.denied
        let recovered = scanner.recoveredAccess(true)
        #expect(recovered)
        #expect(scanner == .waiting)
        #expect(!scanner.shouldPrepare(manual: true, problem: nil))
        #expect(!scanner.shouldPrepare(manual: false, problem: "Invalid QR code"))
        #expect(scanner.shouldPrepare(manual: false, problem: nil))
    }

    @Test func importRestoresThePreviousIdlePolicy() {
        let app = UIApplication.shared
        let original = app.isIdleTimerDisabled
        defer { app.isIdleTimerDisabled = original }
        for previous in [false, true] {
            app.isIdleTimerDisabled = previous
            let lock = ImportWakeLock()
            lock.setActive(true)
            lock.setActive(true)
            #expect(app.isIdleTimerDisabled)
            lock.setActive(false)
            lock.setActive(false)
            #expect(app.isIdleTimerDisabled == previous)
        }
    }

    @Test func failedEditStillSavesTheCover() async {
        var list = Playlist.with { $0.entries = [.with { $0.id = "entry" }] }
        var draft = PlaylistDraft(list)
        draft.remove([0])
        draft.cover = .automatic(true)
        let errors = await draft.save(current: { list }) { _ throws(HubError) in
            throw HubError(.timeout)
        } upload: { _ in
            list.revision += 1
        }
        #expect(errors == [HubError(.timeout)])
        #expect(draft.cover == nil && draft.edits.count == 1)
    }

    @Test func changingRevisionEventuallyYieldsARetryWithRowsIntact() async {
        var calls = 0
        let store = SongStore(errors: errors) { _, offset in
            calls += 1
            return .with {
                $0.totalCount = 10
                $0.revision = Int64(calls)
                $0.songs = [.with { $0.id = String(offset) }]
            }
        }
        await store.reload()
        await store.next()
        #expect(calls < 12 && store.problem != nil && !store.loading)
        #expect(store.rows.map(\.id) == ["0"])
    }

    @Test func corruptPairingIsAnError() {
        do { _ = try PairingStore.decode(Data("bad".utf8)); Issue.record("Accepted corrupt pairing") }
        catch { #expect(error.reason == .phone(.keychain) && !error.detail.isEmpty) }
    }

    @Test func relativeCoversAreScopedByServer() {
        let source = ArtworkSource.remote(URL(string: "/covers/song.jpg")!)
        let loader = ArtworkLoader.shared
        #expect(
            loader.key(source, 88, server: URL(string: "https://one.example"))
                != loader.key(source, 88, server: URL(string: "https://two.example")))
    }

    @Test func stopAndResumeAtConfirmedBatchBoundary() async throws {
        let tracks = (1...1050).map { LibraryTrack(itemID: UInt64($0), metadata: .init(), hasArtwork: false) }
        let job = SongImport(tracks)
        var sent: [UInt64] = []
        try await job.run { batch in
            sent += batch.map(\.itemID)
            job.stop()
        }
        #expect(job.completed == 250)
        try await job.run { batch in
            #expect(batch.count <= 500)
            sent += batch.map(\.itemID)
        }
        #expect(sent == tracks.map(\.itemID))
    }

    @Test func cancelRestoresPlaylistAndCover() {
        let list = Playlist.with {
            $0.cover.url = "/covers/old.jpg"
            $0.entries = [.with { $0.id = "song" }]
        }
        var draft = PlaylistDraft(list)
        draft.cover = .automatic(true)
        draft.remove([0])
        draft.cancel(list)
        #expect(draft.cover == nil)
        #expect(draft.edits.isEmpty)
        #expect(draft.entries == list.entries)
        #expect(list.cover.url == "/covers/old.jpg")
    }

    @Test func credentialsOnlyForRelativeCoverPaths() throws {
        let pairing = Pairing(address: URL(string: "https://music.example:8443")!, deviceID: "test", deviceKey: "test")
        let request = try #require(CoverRequest.make(URL(string: "/covers/ab12.jpg")!, pairing: pairing))
        #expect(request.url?.absoluteString == "https://music.example:8443/covers/ab12.jpg")
        #expect(request.value(forHTTPHeaderField: "Authorization") != nil)
        for path in [
            "//other.example/covers/a.jpg", "/covers/../other", "/covers/%2Fexternal.jpg",
            "https://music.example:8443/covers/ab12.jpg", "https://other.example/a.png",
            "http://music.example/covers/a.jpg",
        ] {
            let request = CoverRequest.make(URL(string: path)!, pairing: pairing)
            #expect(request?.value(forHTTPHeaderField: "Authorization") == nil)
        }
    }

    @Test func photoBecomesSquareJPEGWithoutOriginalMetadata() async throws {
        let image = UIGraphicsImageRenderer(size: CGSize(width: 150, height: 300)).image { context in
            UIColor.purple.setFill()
            context.fill(CGRect(x: 0, y: 0, width: 150, height: 300))
        }
        let bytes = await CoverImage.jpeg(image, side: 1200)
        let data = try #require(bytes)
        let jpeg = try #require(UIImage(data: data))
        #expect(jpeg.size == CGSize(width: 1200, height: 1200))
        #expect(data.count <= 2 << 20)
        let source = try #require(CGImageSourceCreateWithData(data as CFData, nil))
        let props = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [String: Any]
        #expect(props?[kCGImagePropertyGPSDictionary as String] == nil)
    }
}
