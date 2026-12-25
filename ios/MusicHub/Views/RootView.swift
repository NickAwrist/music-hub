import SwiftUI

struct RootView: View {
    @Environment(AppModel.self) private var model

    @State private var settings = false
    @State private var tab = 0
    @Environment(\.accessibilityReduceMotion) private var reduced

    var body: some View {
        @Bindable var model = model
        Group {
            if let step = model.step {
                ConfigurationScene(step: step).transition(.opacity)
            } else if let session = model.session {
                @Bindable var playback = session.playback
                TabView(selection: $tab) {
                    if session.songs.supported != false {
                        Tab("Songs", systemImage: "music.note", value: 0) { SongsView(session: session) }
                    }
                    Tab("Playlists", systemImage: "music.note.list", value: 1) { LibraryView(session: session) }
                    Tab("Search", systemImage: "magnifyingglass", value: 2, role: .search) {
                        SearchTab(session: session)
                    }
                }
                .modifier(PlayerAccessory(session: session, settings: { settings = true }))
                .environment(\.showHubSettings, $settings)
                .sheet(isPresented: $settings) { SettingsView() }
                .onChange(of: session.songs.supported, initial: true) { _, available in
                    if available == false && tab == 0 { tab = 1 }
                }
                .failureAlert("Playback", $playback.miniError)
                .fullScreenCover(isPresented: $playback.presented) { NowPlayingView(session: session) }
                .onChange(of: playback.now.state) { _, state in
                    if state == .stopped { playback.presented = false }
                }
                .id(ObjectIdentifier(session))
                .task(id: session.link.status == .connected) {
                    await session.playlists.refresh()
                    if session.link.status == .connected && session.songs.problem != nil {
                        await session.songs.reload()
                    }
                }
            } else {
                ContentUnavailableView(
                    "Waiting for the first unlock", systemImage: "lock",
                    description: Text("Unlock the phone once after a restart, then open Music Hub."))
            }
        }
        .animation(reduced ? nil : .easeInOut(duration: 0.42), value: model.step == nil)
        .onChange(of: model.step) { previous, step in
            if previous == .overview && step == nil { settings = true }
            if step == .landing { tab = 0 }
            if step != nil { settings = false }
        }
        .failureAlert("Music Hub", $model.problem)
        .alert(
            model.session == nil ? "Connect to this server?" : "Switch servers?",
            isPresented: Binding(get: { model.offeredLink != nil }, set: { if !$0 { model.offeredLink = nil } }),
            presenting: model.offeredLink
        ) { link in
            Button("Connect") { model.pair(with: link) }
            Button("Cancel", role: .cancel) {}
        } message: { link in
            if model.session != nil {
                Text(
                    "Connect to \(link.address.host() ?? "the new server")? This iPhone will disconnect from \(model.serverName). Your songs and playlists will stay there."
                )
            } else {
                Text("Only connect to \(link.address.absoluteString) if you created this code on your server.")
            }
        }
    }
}
