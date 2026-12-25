import Foundation
import Testing

@testable import MusicHub

@MainActor
struct PairingTests {
    private let hub = URL(string: "https://hub.example:3400")!

    @Test func readsTheLinkFromHubPair() throws {
        let link = try #require(PairingLink(URL(string: "musichub://pair?url=https%3A%2F%2Fhub.example%3A3400%2F&code=012345")!))
        #expect(link.address == hub)
        #expect(link.code == "012345")
    }

    @Test(arguments: [
        "musichub://pair?url=https://hub.example",
        "musichub://pair?code=123456",
        "musichub://pair?url=https://hub.example&code=12345",
        "musichub://pair?url=file:///etc&code=123456",
        "https://pair?url=https://hub.example&code=123456",
    ])
    func refusesOtherLinks(_ text: String) {
        #expect(PairingLink(URL(string: text)!) == nil)
    }

    @Test func aTypedHostNameMeansHTTPS() {
        #expect(PairingLink.address(" hub.example:3400 ") == hub)
        #expect(PairingLink.address("two words") == nil)
        #expect(PairingLink.code("123 456") == "123456")
    }

    @Test func aWrongCodeStaysOnTheStepAndSaysSo() async {
        var paired: [Pairing] = []
        let model = PairingModel(
            errors: ErrorHandler(log: ConnectionLog(file: nil)),
            pair: { _, _ throws(HubError) in throw HubError(.pairingCodeRejected) },
            onPaired: { paired.append($0) })
        model.address = "hub.example"
        model.code = "123456"
        await model.connect()
        #expect(model.problem == ErrorHandler.decide(HubError(.pairingCodeRejected)).sentence)
        #expect(!model.isPairing)
        #expect(paired.isEmpty)
    }

    @Test func anAnswerAfterCancellingIsDropped() async {
        var paired: [Pairing] = []
        var answer: CheckedContinuation<Void, Never>?
        let model = PairingModel(
            errors: ErrorHandler(log: ConnectionLog(file: nil)),
            pair: { address, code throws(HubError) in
                await withCheckedContinuation { answer = $0 }
                return Pairing(address: address, deviceID: "d", deviceKey: "k")
            },
            onPaired: { paired.append($0) })
        model.address = "hub.example"
        model.code = "123456"
        let connecting = Task { await model.connect() }
        await eventually("asked") { answer != nil }
        model.cancel()
        answer?.resume()
        await connecting.value
        #expect(paired.isEmpty)
    }

    @Test func aSecondTapDoesNotUseTheCodeTwice() async {
        var asked = 0
        var answer: CheckedContinuation<Void, Never>?
        let model = PairingModel(
            errors: ErrorHandler(log: ConnectionLog(file: nil)),
            pair: { address, _ throws(HubError) in
                asked += 1
                await withCheckedContinuation { answer = $0 }
                return Pairing(address: address, deviceID: "d", deviceKey: "k")
            },
            onPaired: { _ in })
        let link = PairingLink(address: hub, code: "123456")
        let first = Task { await model.use(link) }
        await eventually("asked") { answer != nil }
        await model.use(link)
        #expect(asked == 1)
        #expect(model.isPairing)
        answer?.resume()
        await first.value
        #expect(!model.isPairing)
    }

    @Test func theKeychainKeepsOnePairing() throws {
        let store = PairingStore(service: "test.\(UUID())")
        defer { if (try? store.clear()) == nil { Issue.record("Keychain cleanup failed") } }
        #expect(try store.load() == nil)
        try store.save(Pairing(address: hub, deviceID: "1", deviceKey: "k1"))
        try store.save(Pairing(address: hub, deviceID: "2", deviceKey: "k2"))
        #expect(try store.load()?.deviceID == "2")
        try store.clear()
        #expect(try store.load() == nil)
    }
}
