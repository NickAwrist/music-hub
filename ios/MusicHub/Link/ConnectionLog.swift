import Foundation
import Observation

/// On-device rolling log of connection and command events.
@MainActor
@Observable
final class ConnectionLog {
    struct Entry: Codable, Identifiable, Equatable {
        var id = UUID()
        var date: Date
        var text: String
        /// Foreground or background, and the selected player.
        var context: String
        /// Repeat count and latest timestamp for consecutive identical entries.
        var count: Int?
        var lastDate: Date?
    }

    private(set) var entries: [Entry]
    @ObservationIgnored var context: () -> String = { "" }
    @ObservationIgnored private let writer: FileWriter<[Entry]>?
    @ObservationIgnored private let limit = 500

    init(file: URL?) {
        writer = file.map(FileWriter.init)
        entries = []
        do { entries = try writer?.read() ?? [] }
        catch { storageFailure(HubError(.storage, cause: error)) }
    }

    /// Coalesces consecutive identical entries so outages do not fill the log.
    func add(_ text: String, persist: Bool = true) {
        if var last = entries.last, last.text == text, last.context == context() {
            last.count = (last.count ?? 1) + 1
            last.lastDate = .now
            entries[entries.count - 1] = last
        } else {
            entries.append(Entry(date: .now, text: text, context: context()))
            if entries.count > limit { entries.removeFirst(entries.count - limit) }
        }
        if persist { save() }
    }

    func clear() {
        entries = []
        save()
    }

    private func save() {
        writer?.save(entries) { [weak self] in self?.storageFailure($0) }
    }

    private func storageFailure(_ error: HubError) {
        // Keep this in memory. Writing it to the failing file would recurse.
        ErrorHandler(log: self).handle(error, during: "Connection log", persist: false)
    }
}
