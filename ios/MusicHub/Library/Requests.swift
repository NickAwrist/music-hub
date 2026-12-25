import Foundation
import Observation

/// Async screen loader that discards results from superseded requests.
@MainActor
@Observable
final class Loaded<Value: Sendable> {
    private(set) var value: Value?
    private(set) var problem: String?
    @ObservationIgnored private var latest: UUID?
    private let errors: ErrorHandler

    init(errors: ErrorHandler) { self.errors = errors }

    func load(_ activity: String, _ work: () async throws(HubError) -> Value) async {
        let request = UUID()
        latest = request
        do throws(HubError) {
            let answer = try await work()
            guard latest == request else { return }
            value = answer
            problem = nil
        } catch {
            guard latest == request else { return }
            if let sentence = errors.handle(error, during: activity).sentence { problem = sentence }
        }
    }

    func clear() {
        latest = nil
        value = nil
        problem = nil
    }
}

/// Tracks a user-triggered async action, keeping `isRunning` and `failure` scoped to the latest attempt.
@MainActor
@Observable
final class PersonRequest {
    private(set) var isRunning = false
    var failure: String?
    @ObservationIgnored private var latest: UUID?
    private let errors: ErrorHandler

    init(errors: ErrorHandler) { self.errors = errors }

    @discardableResult
    func run(_ activity: String, _ work: () async throws(HubError) -> Void) async -> Bool {
        let attempt = UUID()
        latest = attempt
        isRunning = true
        defer { if latest == attempt { isRunning = false } }
        do throws(HubError) {
            try await work()
            return true
        } catch {
            let sentence = errors.handle(error, during: activity).sentence
            if latest == attempt { failure = sentence }
            return false
        }
    }
}
