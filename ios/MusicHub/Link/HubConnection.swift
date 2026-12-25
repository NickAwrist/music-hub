import Foundation

enum HubEvent: Sendable {
    case heartbeat
    case command(DeviceCommand)
}

protocol HubConnection: Sendable {
    func events(rails: [Provider]) -> AsyncThrowingStream<HubEvent, any Error>
    func send(_ result: ResultReport) async throws(HubError)
    func send(_ playback: PlaybackReport) async throws(HubError)
}
