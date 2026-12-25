import Testing
import UIKit

@testable import MusicHub

@MainActor
struct PersonalCoversTests {
    private func collection(_ count: Int) -> PersonalCovers {
        var covers = PersonalCovers()
        for index in 0..<count {
            covers.add(album: String(index), title: "Track \(index)", artist: "Artist") { UIImage() }
        }
        return covers
    }

    @Test func enoughAlbumsFillAllThirtyFivePositionsOnce() {
        let covers = collection(50)
        let titles = (0..<35).compactMap { covers.tile($0 / 5, $0 % 5)?.title }
        #expect(Set(titles).count == 35)
        #expect(covers.records.count == 35)
    }

    @Test(arguments: 1...34)
    func sparseCollectionsRepeatOnlyPersonalArtwork(_ count: Int) {
        let covers = collection(count)
        for row in 0..<7 {
            for column in 0..<5 {
                let tile = covers.tile(row, column)
                #expect(tile != nil)
                if count > 1 {
                    #expect(tile?.title != covers.tile(row + 1, column)?.title)
                    #expect(tile?.title != covers.tile(row, column + 1)?.title)
                }
            }
        }
    }

    @Test func uploadsWithoutArtAndEmptyLibrariesUseDrawings() {
        var covers = PersonalCovers()
        #expect(covers.tile(0, 0) == nil)
        covers.add(album: "Piano", title: "Upload", artist: "One") { nil }
        #expect(covers.tile(3, 2) == nil)
        #expect(covers.sample == nil)
        #expect(covers.unillustrated?.title == "Upload")
    }

    @Test func brokenImagesDoNotClaimAnAlbumOrEraseEarlierCovers() {
        var covers = collection(1)
        covers.add(album: "Piano", title: "Broken", artist: "One") { nil }
        covers.add(album: "Piano", title: "Working", artist: "Two") { UIImage() }
        covers.add(album: "PIANO", title: "Duplicate", artist: "Two") { UIImage() }
        #expect(covers.records.map(\.title) == ["Track 0", "Working"])
        #expect(covers.sample?.artist == "Artist")
        #expect(covers.sample?.image === covers.records.first?.image)
    }

    @Test func refusalDoesNotReadThePhone() async {
        let result = await PersonalCovers.choose(authorized: false) {
            Issue.record("Access was refused")
            return collection(1)
        } server: {
            collection(0)
        }
        #expect(result.records.isEmpty)
    }

    @Test(arguments: [true, false])
    func pairedServerFillsAnEmptyWall(_ allowed: Bool) async {
        let result = await PersonalCovers.choose(authorized: allowed) {
            collection(0)
        } server: {
            collection(3)
        }
        #expect(result.records.count == 3)
        #expect(result.sample?.title == "Track 0")
    }

    @Test func evenOnePhoneCoverTakesPriority() async {
        let result = await PersonalCovers.choose(authorized: true) {
            collection(1)
        } server: {
            Issue.record("Should not query the hub")
            return collection(3)
        }
        #expect(result.records.count == 1)
    }
}
