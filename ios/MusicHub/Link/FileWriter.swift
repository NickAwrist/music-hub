import Foundation

// Reads from a replacement store must follow the previous store’s queued writes.
private let queue = DispatchQueue(label: Bundle.main.bundleIdentifier! + ".files", qos: .utility)

/// Encodes and writes one file off the main thread in FIFO order.
final class FileWriter<Contents: Encodable & Sendable>: Sendable {
    private let file: URL

    init(file: URL) { self.file = file }

    func save(_ contents: Contents, onFailure: @escaping @MainActor @Sendable (HubError) -> Void) {
        queue.async {
            do { try self.write(contents) } catch {
                let failure = HubError(.storage, cause: error)
                Task { @MainActor in onFailure(failure) }
            }
        }
    }

    func saveNow(_ contents: Contents) throws {
        try queue.sync { try write(contents) }
    }

    private func write(_ contents: Contents) throws {
        let data = try JSONEncoder().encode(contents)
        try data.write(to: file, options: [.atomic, .completeFileProtectionUntilFirstUserAuthentication])
    }
}

extension FileWriter where Contents: Decodable {
    func read() throws -> Contents? {
        do {
            return try queue.sync { try JSONDecoder().decode(Contents.self, from: Data(contentsOf: file)) }
        } catch CocoaError.fileReadNoSuchFile { return nil }
    }
}
