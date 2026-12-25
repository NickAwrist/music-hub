import SwiftUI

@main
struct MusicHubApp: App {
    @State private var model: AppModel
    @Environment(\.scenePhase) private var phase

    /// Skip app startup when hosted by XCTest; unit tests construct their own dependencies.
    private static let isTesting = ProcessInfo.processInfo.environment["XCTestConfigurationFilePath"] != nil

    var body: some Scene {
        WindowGroup {
            RootView()
                .environment(model)
                .onOpenURL { model.open(link: $0) }
        }
        .onChange(of: phase) { _, phase in
            switch phase {
            case .active: model.cameToFront()
            case .background: model.wentBehind()
            default: break
            }
        }
    }

    init() {
        let model = AppModel()
        if !Self.isTesting { model.start() }
        _model = State(initialValue: model)
    }
}
