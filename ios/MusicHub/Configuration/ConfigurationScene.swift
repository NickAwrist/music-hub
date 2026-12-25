import MediaPlayer
import SwiftUI

struct ConfigurationScene: View {
    let step: AppModel.Step
    @Environment(AppModel.self) private var model
    @Environment(\.accessibilityReduceMotion) private var reduced
    @Environment(\.openURL) private var openURL
    @State private var wall = PersonalCovers()
    @State private var asking = false

    var body: some View {
        NavigationStack {
            scene
                .navigationBarTitleDisplayMode(.inline)
                .toolbarBackground(.clear, for: .navigationBar)
                .toolbarBackground(.visible, for: .navigationBar)
                .toolbarColorScheme(.dark, for: .navigationBar)
                .toolbar {
                    if model.configuring && step != .connected {
                        ToolbarItem(placement: .topBarLeading) {
                            Button("Back", systemImage: "chevron.backward") {
                                switch step {
                                case .overview: model.leaveConfiguration()
                                case .connect: model.cancelSwitch()
                                default: model.step = .overview
                                }
                            }
                        }
                    }
                }
        }
    }

    private var scene: some View {
        ZStack {
            AlbumWall(step: step, covers: wall)
            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    content
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, 24).padding(.vertical, 24)
                .background {
                    if step != .landing {
                        LinearGradient(
                            colors: [.clear, Color(uiColor: .systemBackground).opacity(0.86)],
                            startPoint: .top, endPoint: UnitPoint(x: 0.5, y: 0.38)
                        )
                        .padding(.top, -100).ignoresSafeArea(edges: .bottom)
                    }
                }
                .id(step).transition(.opacity.combined(with: reduced ? .identity : .offset(y: 14)))
            }
            .defaultScrollAnchor(.bottom, for: .alignment)
            .scrollBounceBehavior(.basedOnSize)
            .scrollDismissesKeyboard(.interactively)
        }
        .animation(reduced ? nil : .smooth(duration: 0.52), value: step)
        .personalArtwork($wall)
        .task(id: model.session.map(ObjectIdentifier.init)) {
            if let session = model.session, session.songs.supported == nil { await session.songs.reload() }
        }
        .task(id: step) {
            if step == .connected {
                guard (try? await Task.sleep(for: .seconds(1.2))) != nil else { return }
                if model.configuring {
                    model.step = .overview
                } else if model.musicPermission == .notDetermined {
                    model.step = .welcome
                } else {
                    model.step = model.hasMusic ? .playlists : .locked
                }
            } else if step == .landing {
                if !reduced { try? await Task.sleep(for: .milliseconds(350)) }
                if !Task.isCancelled { model.leaveConfiguration() }
            }
        }
        .sensoryFeedback(.impact(weight: .light), trigger: wall.records.isEmpty) { old, new in old && !new && !reduced }
    }

    @ViewBuilder private var content: some View {
        switch step {
        case .welcome:
            SceneTitle("Music Hub", large: true)
            Text("Your songs and playlists, on your own server.").font(.title3)
            SceneButton("Continue with Apple Music", busy: asking) { requestAccess() }
        case .reveal:
            SceneTitle(wall.records.isEmpty ? "Apple Music Connected" : "Your Music")
            Text(
                model.pairing == nil
                    ? "Next, connect your server."
                    : "Choose playlists to bring into Music Hub."
            ).font(.title3)
            SceneButton(model.pairing == nil ? "Connect Server" : "Choose Playlists") {
                model.step = model.pairing == nil ? .connect : .playlists
            }
        case .denied, .music:
            SceneTitle("Apple Music")
            Text(
                model.hasMusic
                    ? "Music Hub can play songs and read your playlists."
                    : "Allow access in Settings to play Apple Music and import playlists."
            ).font(.title3)
            if model.musicPermission == .notDetermined {
                SceneButton("Allow Apple Music", busy: asking) { requestAccess() }
            } else {
                SceneButton("Open iPhone Settings") {
                    if let url = URL(string: UIApplication.openSettingsURLString) { openURL(url) }
                }
            }
            if !model.configuring {
                Button("Continue Without Access") {
                    model.step = model.pairing == nil ? .connect : .locked
                }.sceneLink()
            }
        case .connect:
            if let pairing = model.onboarding { PairingView(pairing: pairing) }
        case .connected:
            Label("Connected", systemImage: "checkmark.circle.fill").font(.headline)
            SceneTitle(model.serverName)
        case .playlists:
            if let session = model.session { PlaylistPicker(session: session) }
        case .locked:
            LockedPlayback(covers: wall)
        case .overview, .server:
            ConfigurationOptions(server: step == .server)
        case .landing:
            EmptyView()
        }
    }

    private func requestAccess() {
        asking = true
        Task {
            await model.askForMusic()
            asking = false
            guard model.step == .welcome || model.step == .music else { return }
            if model.configuring { model.step = .music } else { model.step = model.hasMusic ? .reveal : .denied }
        }
    }
}

struct SceneTitle: View {
    let title: String
    var large = false
    @ScaledMetric(relativeTo: .largeTitle) private var size: CGFloat = 38
    init(_ title: String, large: Bool = false) {
        self.title = title
        self.large = large
    }
    var body: some View {
        Text(title).font(.system(size: min(size * (large ? 1.44 : 1), 58), weight: .bold))
            .tracking(-1.3).fixedSize(horizontal: false, vertical: true).accessibilityAddTraits(.isHeader)
    }
}

struct SceneButton: View {
    @Environment(\.isEnabled) private var enabled
    let title: String
    let busy: Bool
    let action: () -> Void
    init(_ title: String, busy: Bool = false, action: @escaping () -> Void) {
        self.title = title
        self.busy = busy
        self.action = action
    }
    var body: some View {
        Button(action: action) {
            HStack(spacing: 10) {
                Text(title).multilineTextAlignment(.leading)
                Spacer()
                if busy {
                    ProgressView().accessibilityLabel(title)
                } else {
                    Image(systemName: "arrow.right").accessibilityHidden(true)
                }
            }.font(.headline).padding(.horizontal, 21).padding(.vertical, 18)
                .foregroundStyle(enabled ? Color(uiColor: .systemBackground) : Color.primary.opacity(0.7))
                .background(enabled ? Color.primary : Color(uiColor: .systemGray5), in: .rect(cornerRadius: 18))
                .contentShape(.rect)
        }.buttonStyle(ScenePressStyle()).disabled(busy)
    }
}

private struct ScenePressStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label.opacity(configuration.isPressed ? 0.72 : 1)
    }
}

extension View {
    func sceneLink() -> some View {
        font(.headline).buttonStyle(.plain).frame(minHeight: 44)
    }
}
