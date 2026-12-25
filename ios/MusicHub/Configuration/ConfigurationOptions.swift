import MediaPlayer
import SwiftUI

struct ConfigurationOptions: View {
    let server: Bool
    @Environment(AppModel.self) private var model
    private enum Change { case remove, replace }
    @State private var change: Change?

    var body: some View {
        VStack(alignment: .leading, spacing: 18) {
            SceneTitle(server ? "Server" : "Configure")
            if server {
                Text(model.serverName).font(.title2.bold())
                Text(model.connected ? "Connected" : "Offline").foregroundStyle(.secondary)
                SceneButton("Connect to Another Server") { change = .replace }
                Button("Remove Server", role: .destructive) { change = .remove }.font(.headline).frame(minHeight: 44)
            } else {
                VStack(spacing: 0) {
                    option(
                        "Server", value: model.serverName + (model.connected ? " · Connected" : " · Offline"),
                        to: .server)
                    Divider()
                    option("Apple Music", value: model.hasMusic ? "Allowed" : "No access", to: .music)
                    Divider()
                    option("Play When Locked", value: lockState, to: .locked)
                }.padding(.horizontal, 18).background(.regularMaterial, in: .rect(cornerRadius: 22))
            }
        }
        .alert(
            change == .remove ? "Remove this server?" : "Switch servers?",
            isPresented: Binding(get: { change != nil }, set: { if !$0 { change = nil } }), presenting: change
        ) { choice in
            Button(choice == .remove ? "Remove" : "Continue", role: choice == .remove ? .destructive : nil) {
                if choice == .remove { model.forgetServer() } else { model.switchServer() }
            }
            Button("Cancel", role: .cancel) {}
        } message: { choice in
            Text(
                choice == .remove
                    ? "This iPhone will disconnect from \(model.serverName). Songs and playlists will stay on the server."
                    : "This iPhone will disconnect from \(model.serverName) when the new server connects. Songs and playlists will stay on the current server."
            )
        }
    }

    private var lockState: String {
        if case .lost(let reason) = model.stayReady.state { return reason }
        return model.wantsStayReady ? "On" : "Off"
    }

    private func option(_ title: String, value: String, to target: AppModel.Step) -> some View {
        Button {
            model.step = target
        } label: {
            HStack {
                VStack(alignment: .leading, spacing: 4) {
                    Text(title).font(.headline)
                    Text(value).font(.subheadline).foregroundStyle(.secondary)
                }
                Spacer()
                Image(systemName: "chevron.right").foregroundStyle(.secondary)
            }.padding(.vertical, 14).contentShape(.rect)
        }.buttonStyle(.plain)
    }
}
