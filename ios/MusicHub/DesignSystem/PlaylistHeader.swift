import SwiftUI

extension View {
    func primaryAction() -> some View {
        modifier(PrimaryAction())
    }
}

private struct PrimaryAction: ViewModifier {
    @Environment(\.isEnabled) private var enabled

    func body(content: Content) -> some View {
        content.buttonStyle(.borderedProminent)
            .tint(Color(red: 0.26, green: 0.27, blue: 0.84))
            .foregroundStyle(enabled ? Color.white : Color.primary)
            .font(.headline)
    }
}

struct PlaylistActionLabel: View {
    let title: LocalizedStringKey
    let symbol: String

    var body: some View {
        HStack(spacing: 6) {
            Image(systemName: symbol).accessibilityHidden(true)
            Text(title)
        }.frame(maxWidth: .infinity)
    }
}

struct PlaylistHeader<Cover: View, Actions: View>: View {
    let name: String
    let songs: [Song]
    let provider: Provider?
    var editing = false
    @ViewBuilder let cover: () -> Cover
    @ViewBuilder let actions: () -> Actions

    var body: some View {
        VStack(spacing: 16) {
            cover().frame(width: 218, height: 218).shadow(color: .black.opacity(0.2), radius: 14, y: 8)
            if editing && provider == .appleMusic {
                Text("Cover changes only in Music Hub.").font(.footnote).foregroundStyle(.secondary)
            }
            VStack(spacing: 5) {
                Text(name).font(.title.bold()).multilineTextAlignment(.center)
                HStack {
                    if let provider { SourceIcon(provider: provider, size: 16) }
                    Text(summary).font(.subheadline).foregroundStyle(.secondary)
                }
            }
            if !editing { actions().controlSize(.large) }
        }.frame(maxWidth: .infinity).padding(.vertical, 10).listRowSeparator(.hidden)
    }

    private var summary: String {
        let count = songs.count == 1 ? "1 song" : "\(songs.count) songs"
        guard !songs.isEmpty, songs.allSatisfy({ $0.durationMs > 0 }) else { return count }
        let seconds = songs.reduce(0) { $0 + $1.durationMs } / 1000
        let duration = Duration.seconds(seconds).formatted(
            .units(allowed: [.hours, .minutes, .seconds], width: .abbreviated, maximumUnitCount: 2))
        return "\(count) · \(duration)"
    }
}
