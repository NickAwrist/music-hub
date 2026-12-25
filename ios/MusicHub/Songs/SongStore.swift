import Foundation
import Observation

@MainActor @Observable
final class SongStore {
    typealias Fetch = @MainActor (SongView, Int) async throws(HubError) -> SongPage?
    private let fetch: Fetch
    private let errors: ErrorHandler
    private var request: UUID?
    private var requested: SongView?
    private var revision: Int64?
    private(set) var view = SongView()
    private(set) var supported: Bool?
    private(set) var rows: [Song] = []
    private(set) var total = 0
    private(set) var problem: String?
    private var membership: [String: Bool] = [:]
    var loaded: Bool { revision != nil }
    var more: Bool { rows.count < total }
    var loading: Bool { request != nil }

    init(errors: ErrorHandler, fetch: @escaping Fetch) {
        self.errors = errors
        self.fetch = fetch
        view.sort = SongSort(rawValue: UserDefaults.standard.integer(forKey: "songSort")) ?? .recentlyAdded
        if view.sort == .unspecified { view.sort = .recentlyAdded }
    }

    func contains(_ song: Song) -> Bool { membership[song.id] ?? song.hasInLibrarySince }
    func mark(_ id: String, kept: Bool) { membership[id] = kept }

    func reload(_ query: SongView? = nil) async {
        if let query { requested = query }
        await load(requested ?? view, extending: false)
    }

    func next() async {
        guard more, !loading, requested == nil || requested == view else { return }
        await load(view, extending: true)
    }

    private func load(_ query: SongView, extending: Bool) async {
        let token = UUID()
        request = token
        defer { if request == token { request = nil } }
        // Publish a coherent replacement only after reaching the previous viewport.
        let goal = query == view ? rows.count + (extending ? 1 : 0) : 1
        var staged = extending ? rows : []
        var snapshot = extending ? revision : nil
        var restarts = 0
        while !Task.isCancelled {
            do throws(HubError) {
                let page = try await fetch(query, staged.count)
                guard token == request, !Task.isCancelled else { return }
                guard let page else {
                    supported = false
                    return
                }
                supported = true
                if let previous = snapshot, previous != page.revision {
                    restarts += 1
                    guard restarts <= 3 else {
                        throw HubError(.changingSongs)
                    }
                    staged = []
                    snapshot = nil
                    continue
                }
                if !extending && staged.isEmpty && query == view && revision == page.revision {
                    problem = nil
                    return
                }
                snapshot = page.revision
                staged.append(contentsOf: page.songs)
                if staged.count < min(goal, Int(page.totalCount)) {
                    guard !page.songs.isEmpty else { throw HubError(.unexpected) }
                    continue
                }
                problem = nil
                view = query
                revision = page.revision
                total = Int(page.totalCount)
                for song in staged.dropFirst(extending && restarts == 0 ? rows.count : 0) { membership[song.id] = true }
                rows = staged
                return
            } catch {
                guard token == request, !Task.isCancelled else { return }
                problem = errors.handle(error, during: "Loading songs").sentence
                return
            }
        }
    }
}

// First scalar of the hub's song.Fold sort key (internal/song/text.go).
enum SongIndex {
    private static let folded: [Unicode.Scalar: String] = {
        let groups = [
            "A": "àáâãäåāăąæ&+",
            "C": "çćĉċč",
            "D": "ďđð",
            "E": "èéêëēĕėęě",
            "G": "ĝğġģ",
            "H": "ĥħ",
            "I": "ìíîïĩīĭįı",
            "J": "ĵ",
            "K": "ķ",
            "L": "ĺļľł",
            "N": "ñńņň",
            "O": "òóôõöōŏőœø",
            "R": "ŕŗř",
            "S": "śŝşšșß",
            "T": "ţťțþ",
            "U": "ùúûüũūŭůűų",
            "W": "ŵ",
            "Y": "ýÿŷ",
            "Z": "źżž",
        ]
        var result: [Unicode.Scalar: String] = [:]
        for (initial, letters) in groups {
            for letter in letters.unicodeScalars { result[letter] = initial }
        }
        return result
    }()

    static func initial(_ name: String) -> String {
        for scalar in name.unicodeScalars {
            let narrow = (0xff01...0xff5e).contains(scalar.value) ? Unicode.Scalar(scalar.value - 0xfee0)! : scalar
            guard let lower = String(narrow).lowercased().unicodeScalars.first, lower != "ʼ" else { continue }
            if let initial = folded[lower] { return initial }
            switch lower.properties.generalCategory {
            case .uppercaseLetter, .lowercaseLetter, .titlecaseLetter, .modifierLetter, .otherLetter, .decimalNumber:
                return String(lower).uppercased()
            default: continue
            }
        }
        return ""
    }
}
