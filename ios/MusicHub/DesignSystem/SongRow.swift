import SwiftUI

struct SongRow: View {
    @Environment(AppModel.self) private var model
    let song: Song
    @Environment(\.dynamicTypeSize) private var type
    var linkedProvider: Provider?
    var artwork: ArtworkSource?
    var entryID: String?
    var showsDuration = true
    var status: (text: String, icon: String)?

    var body: some View {
        let now = model.session?.playback.now
        let current = !song.id.isEmpty && now?.song?.id == song.id && now?.isActive == true
        HStack(spacing: 12) {
            ArtworkView(source: artwork ?? model.session?.artwork.source(for: song, entryID: entryID)).frame(width: 46)
                .overlay { if current { PlayingMark(playing: now?.state == .playing) } }
            VStack(alignment: .leading, spacing: 1) {
                Text(song.title).lineLimit(type >= .xxLarge ? 2 : 1).foregroundStyle(
                    current ? Color.accentColor : .primary)
                HStack(spacing: 5) {
                    SourceIcon(
                        provider: song.sources.isEmpty ? linkedProvider ?? .unspecified : song.provider, size: 14)
                    Text(song.artist).lineLimit(1).font(.subheadline).foregroundStyle(.secondary)
                }
                if let status {
                    Label(status.text, systemImage: status.icon).font(.caption).foregroundStyle(.secondary)
                }
            }
            .multilineTextAlignment(.leading)
            Spacer(minLength: 0)
            if showsDuration, song.durationMs > 0 {
                Text(clockText(Double(song.durationMs) / 1000)).font(.caption.monospacedDigit()).foregroundStyle(
                    .secondary)
            }
        }
        .frame(minHeight: 46).contentShape(.rect)
    }
}

extension SongRow {
    init(entry: PlaylistEntry, linkedProvider: Provider?) {
        self.linkedProvider = linkedProvider
        song = entry.song
        entryID = entry.id
        status =
            switch entry.state {
            case .pending: (entry.note.isEmpty ? "Waiting" : entry.note, "clock")
            case .hubOnly: (entry.note.isEmpty ? "In Music Hub only" : entry.note, "iphone.slash")
            case .local, .synced, .unspecified, .UNRECOGNIZED: nil
            }
    }
}

func clockText(_ seconds: Double) -> String {
    String(format: "%d:%02d", Int(seconds) / 60, Int(seconds) % 60)
}

private struct PlayingMark: View {
    let playing: Bool

    var body: some View {
        RoundedRectangle(cornerRadius: 8).fill(.black.opacity(0.52)).overlay {
            Group {
                if playing { Equalizer() } else { Image(systemName: "pause.fill") }
            }.foregroundStyle(.white)
        }.accessibilityLabel(playing ? "Playing" : "Current song")
    }
}

struct Equalizer: View {
    @Environment(\.scenePhase) private var phase
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        let still = phase != .active || reduceMotion
        TimelineView(.animation(minimumInterval: 1.0 / 15, paused: still)) { time in
            let beat = still ? 0 : time.date.timeIntervalSinceReferenceDate * 6
            HStack(spacing: 3) {
                ForEach(0..<4) { index in
                    Capsule().frame(width: 3, height: 14 + 7 * sin(beat + Double(index) * 1.8))
                }
            }.frame(width: 24, height: 24)
        }.accessibilityHidden(true)
    }
}

extension View {
    func musicRow(coverWidth: CGFloat = 46) -> some View {
        listRowInsets(EdgeInsets(top: 5, leading: 20, bottom: 5, trailing: 20))
            .listRowSeparator(.hidden, edges: .top)
            .listRowSeparator(.visible, edges: .bottom)
            .alignmentGuide(.listRowSeparatorLeading) { _ in coverWidth + 12 }
    }
}
