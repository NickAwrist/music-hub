/// Combined connection, background-readiness, and playback status.
enum Readiness: Equatable {
    case playing
    /// Connected and active in the background and while locked.
    case ready
    /// Connected, but only while the app stays in the foreground.
    case readyWhileOpen(because: String)
    case asleep(because: String)

    init(link: HubLink.Status, stay: StayReady.State, player: PlayerState) {
        switch link {
        case .connected:
            switch stay {
            case _ where player == .playing: self = .playing
            case .on: self = .ready
            case .off: self = .readyWhileOpen(because: "Play When Locked is off.")
            case .lost(let reason): self = .readyWhileOpen(because: reason)
            }
        case .connecting: self = .asleep(because: "Connecting to your server…")
        case .waiting: self = .asleep(because: "Your server is not reachable. Trying again…")
        case .off: self = .asleep(because: "Not connected to your server.")
        }
    }
}

extension StayReady.State {
    func connectionLabel(connected: Bool) -> String {
        guard connected else { return "Offline" }
        return self == .on ? "Connected" : "Connected · Only while open"
    }
}
