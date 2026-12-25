import Foundation

/// Persists handled command IDs and undelivered results across launches to ensure at-most-once execution.
@MainActor
final class CommandStore {
    private struct Record: Codable, Sendable {
        var id: String
        /// Serialized `ReportResultRequest`; nil while execution is in progress.
        var result: Data?
        var isDelivered = false
        /// True after large playlist payloads were stripped post-delivery; nil in legacy records.
        var isTrimmed: Bool?
    }

    private struct Contents: Codable, Sendable {
        var lastPlaySequence: Int64 = 0
        var records: [Record] = []
    }

    enum Known: Equatable {
        case unavailable(HubError)
        case new
        /// Recorded before completion (app terminated mid-command).
        case unfinished
        case finished
    }

    private var contents = Contents()
    private let errors: ErrorHandler
    private let clock: () -> ContinuousClock.Instant
    private var retryRead = false
    private var recoverAfter: ContinuousClock.Instant?
    private let writer: FileWriter<Contents>
    private let limit = 200
    /// Repeats arrive soon after the original, so only the latest delivered results keep full payloads.
    private let payloadsKept = 5

    init(file: URL, errors: ErrorHandler, clock: @escaping () -> ContinuousClock.Instant = { .now }) {
        writer = FileWriter(file: file)
        self.errors = errors
        self.clock = clock
        read()
    }

    private func read() {
        do {
            contents = try writer.read() ?? Contents()
            retryRead = false
        } catch {
            let corrupt = error is DecodingError
            // The hub can replay a kept play for 60s with another 15s to arrive.
            // Leave unreadable bytes untouched until this window passes. Retry
            // transient I/O failures instead of overwriting a valid history.
            if corrupt { recoverAfter = clock().advanced(by: .seconds(75)) }
            retryRead = !corrupt
            errors.handle(HubError(corrupt ? .commandHistory : .storage, cause: error), during: "Reading commands")
        }
    }

    private var unavailable: HubError? {
        if retryRead { return HubError(.storage) }
        if let recoverAfter, clock() < recoverAfter { return HubError(.commandHistory) }
        return nil
    }

    var lastPlaySequence: Int64 { contents.lastPlaySequence }

    func known(_ id: String) -> Known {
        if retryRead { read() }
        if let unavailable { return .unavailable(unavailable) }
        guard let record = contents.records.first(where: { $0.id == id }) else { return .new }
        return record.result == nil ? .unfinished : .finished
    }

    /// Persists the command synchronously before execution so a crash cannot cause duplicate playback.
    func begin(_ command: DeviceCommand) throws(HubError) {
        if let unavailable { throw unavailable }
        var next = contents
        next.records.append(Record(id: command.id))
        if next.records.count > limit { next.records.removeFirst(next.records.count - limit) }
        if case .play = command.action { next.lastPlaySequence = max(next.lastPlaySequence, command.sequence) }
        do { try writer.saveNow(next) } catch { throw HubError(.storage, cause: error) }
        contents = next
    }

    func finish(_ result: ResultReport) {
        do {
            let data = try result.serializedData()
            update(result.commandID) {
                $0.result = data
                $0.isDelivered = false
            }
        } catch { failed(error) }
    }

    func deliver(again id: String) {
        update(id) { $0.isDelivered = false }
    }

    func markDelivered(_ id: String) {
        update(id) { $0.isDelivered = true }
        dropOldPayloads()
    }

    private func dropOldPayloads() {
        let finished = contents.records.indices.filter { contents.records[$0].result != nil }
        for index in finished.dropLast(payloadsKept) {
            let record = contents.records[index]
            guard record.isDelivered, record.isTrimmed != true, let data = record.result else { continue }
            do {
                var result = try ResultReport(serializedBytes: data)
                result.payload = nil
                contents.records[index].result = try result.serializedData()
                contents.records[index].isTrimmed = true
            } catch { failed(error) }
        }
        save()
    }

    var nextUndelivered: ResultReport? {
        for record in contents.records where !record.isDelivered {
            guard let data = record.result else { continue }
            do { return try ResultReport(serializedBytes: data) } catch {
                failed(error)
                update(record.id) { $0.result = nil }
            }
        }
        return nil
    }

    func forgetAll() {
        contents = Contents()
        recoverAfter = nil
        retryRead = false
        do { try writer.saveNow(contents) } catch { failed(error) }
    }

    private func failed(_ error: any Error) {
        errors.handle(HubError(.storage, cause: error), during: "Saving commands")
    }

    private func save() {
        writer.save(contents) { [errors] in errors.handle($0, during: "Saving commands") }
    }

    private func update(_ id: String, _ change: (inout Record) -> Void) {
        guard let index = contents.records.firstIndex(where: { $0.id == id }) else { return }
        change(&contents.records[index])
        save()
    }
}
