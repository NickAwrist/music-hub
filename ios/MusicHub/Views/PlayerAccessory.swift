import SwiftUI

struct PlayerAccessory: ViewModifier {
    let session: HubSession
    let settings: () -> Void
    @Environment(AppModel.self) private var model

    func body(content: Content) -> some View {
        let show = session.playback.now.isActive || notice != nil
        if #available(iOS 26.1, *) {
            content.tabViewBottomAccessory(isEnabled: show) { accessory }
        } else {
            content.tabViewBottomAccessory { if show { accessory } }
        }
    }

    @ViewBuilder private var accessory: some View {
        if session.playback.now.isActive {
            MiniPlayer(session: session)
        } else if let notice {
            Button(action: settings) {
                Label(notice, systemImage: "exclamationmark.circle")
                    .frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal)
            }.buttonStyle(.plain)
        }
    }

    private var notice: String? {
        switch Readiness(link: session.link.status, stay: model.stayReady.state, player: session.playback.now.state) {
        case .playing, .ready: nil
        case .readyWhileOpen: "Playback only while open"
        case .asleep: "Server disconnected"
        }
    }
}
