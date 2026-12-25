import SwiftUI

extension EnvironmentValues {
    @Entry var showHubSettings: Binding<Bool> = .constant(false)
}

struct SettingsGear: View {
    @Environment(\.showHubSettings) private var show
    var body: some View { Button("Settings", systemImage: "gearshape") { show.wrappedValue = true } }
}

struct SettingsView: View {
    @Environment(\.dismiss) private var dismiss
    @Environment(AppModel.self) private var model

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    Button {
                        model.configure()
                    } label: {
                        HStack {
                            VStack(alignment: .leading, spacing: 4) {
                                Text(model.serverName).font(.headline).foregroundStyle(.primary)
                                Text(model.stayReady.state.connectionLabel(connected: model.connected))
                                    .font(.subheadline).foregroundStyle(.secondary)
                            }
                            Spacer()
                            Text("Configure").foregroundStyle(.tint)
                            Image(systemName: "chevron.right").font(.caption.bold()).foregroundStyle(.tertiary)
                        }.contentShape(.rect)
                    }.buttonStyle(.plain)
                } footer: {
                    if case .lost(let reason) = model.stayReady.state { Text(reason) }
                }
                Section { NavigationLink("Advanced") { advanced } }
            }.navigationTitle("Settings").toolbar { Button("Done") { dismiss() } }
        }
    }

    private var advanced: some View {
        @Bindable var model = model
        return Form {
            Picker("Player", selection: $model.playerChoice) {
                Text("Music").tag(AppleMusicRail.PlayerChoice.musicApp)
                Text("Music Hub").tag(AppleMusicRail.PlayerChoice.ownPlayer)
            }
            NavigationLink("Connection Log") { ConnectionLogView(log: model.log) }
            if let sleep = model.stayReady.lastSleep {
                LabeledContent("Last Asleep", value: "\(time(sleep.from)) to \(time(sleep.to))")
            }
            Section("About") {
                LabeledContent("Version", value: "\(info("CFBundleShortVersionString")) (\(info("CFBundleVersion")))")
                LabeledContent("Commit", value: info("HubRevision")).monospaced()
            }
        }.navigationTitle("Advanced")
    }

    private func info(_ key: String) -> String {
        Bundle.main.object(forInfoDictionaryKey: key) as? String ?? "Unknown"
    }

    private func time(_ date: Date) -> String { date.formatted(date: .omitted, time: .standard) }

}

struct ConnectionLogView: View {
    let log: ConnectionLog

    var body: some View {
        List(log.entries.reversed()) { entry in
            VStack(alignment: .leading, spacing: 2) {
                Text(entry.count.map { "\(entry.text): \($0)" } ?? entry.text)
                Text("\(times(entry)) · \(entry.context)")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .monospacedDigit()
            }
        }
        .overlay {
            if log.entries.isEmpty { ContentUnavailableView("Nothing yet", systemImage: "list.bullet") }
        }
        .navigationTitle("Connection Log")
        .toolbar { Button("Clear") { log.clear() } }
    }

    private func times(_ entry: ConnectionLog.Entry) -> String {
        let first = entry.date.formatted(date: .numeric, time: .standard)
        guard let last = entry.lastDate, last != entry.date else { return first }
        return "\(first) to \(last.formatted(date: .omitted, time: .standard))"
    }
}
