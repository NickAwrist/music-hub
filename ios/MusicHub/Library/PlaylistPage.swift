import Foundation
import Observation

@MainActor
@Observable
final class PlaylistPage {
    let id: String
    /// Non-fatal note from the last edit, such as changes not applied to a linked library playlist.
    private(set) var notice: String?
    var failure: String?
    private let store: PlaylistStore
    private let errors: ErrorHandler

    init(id: String, store: PlaylistStore, errors: ErrorHandler) {
        self.id = id
        self.store = store
        self.errors = errors
    }

    var playlist: Playlist? { store.playlist(id) }

    /// Syncs a linked playlist before reloading; uses an unstructured `Task` so pull-to-refresh cancellation does not abort it.
    func refresh() async {
        await Task { await syncAndLoad() }.value
    }

    private func syncAndLoad() async {
        if playlist?.hasLink == true {
            await attempt("Syncing a playlist") { () throws(HubError) in try await store.sync(id) }
        }
        await store.refresh()
    }

    func move(from source: IndexSet, to destination: Int) async {
        guard let entries = playlist?.entries, let from = source.first else { return }
        // SwiftUI `onMove` destination is indexed before removal; the server expects the post-removal index.
        let index = destination > from ? destination - 1 : destination
        guard index != from else { return }
        await edit(entries[from], "Moving a song") { () throws(HubError) in
            try await store.move(entries[from].id, to: index, in: id)
        }
    }

    func remove(at offsets: IndexSet) async {
        guard let entries = playlist?.entries else { return }
        for offset in offsets {
            await remove(entries[offset])
        }
    }

    func remove(_ entry: PlaylistEntry) async {
        await edit(entry, "Removing a song") { () throws(HubError) in
            try await store.remove(entry.id, from: id)
        }
    }

    func rename(to name: String) async {
        let link = playlist.flatMap { $0.hasLink ? $0.link : nil }
        await attempt("Renaming a playlist") { () throws(HubError) in
            try await store.rename(id, to: name)
            return link.map { "Renamed in Music Hub only. “\($0.externalName)” on \($0.provider.icon.label) keeps its name." }
        }
    }

    func delete() async -> Bool {
        await attempt("Deleting a playlist") { () throws(HubError) in
            try await store.delete(id)
            return nil
        }
    }

    /// Only surface the server notice for entries synced with the linked library playlist.
    private func edit(_ entry: PlaylistEntry, _ activity: String, _ work: () async throws(HubError) -> String) async {
        await attempt(activity) { () throws(HubError) in
            let message = try await work()
            return entry.state == .synced ? message : nil
        }
    }

    @discardableResult
    private func attempt(_ activity: String, _ work: () async throws(HubError) -> String?) async -> Bool {
        do throws(HubError) {
            notice = try await work()
            return true
        } catch {
            if let sentence = errors.handle(error, during: activity).sentence { failure = sentence }
            return false
        }
    }
}
