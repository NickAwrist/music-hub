import SwiftUI

@MainActor @Observable
final class ImportSelection {
    private(set) var shown: [LibraryTrack] = []
    private(set) var selected = Set<UInt64>()
    private(set) var busy = false
    private var visible = Set<UInt64>()
    private var selectedCount = 0
    private var request = UUID()
    var all: Bool { !visible.isEmpty && visible.count == selectedCount }

    func filter(_ tracks: [LibraryTrack], text: String) async {
        let token = UUID()
        request = token
        busy = true
        defer { if request == token { busy = false } }
        if !text.isEmpty { try? await Task.sleep(for: .milliseconds(150)) }
        guard !Task.isCancelled, token == request else { return }
        let result = await Self.matches(tracks, text, selected)
        guard !Task.isCancelled, token == request else { return }
        (shown, visible, selectedCount) = result
    }

    @concurrent private static func matches(_ tracks: [LibraryTrack], _ text: String, _ selected: Set<UInt64>) async
        -> ([LibraryTrack], Set<UInt64>, Int)
    {
        let rows =
            text.isEmpty
            ? tracks
            : tracks.filter { track in
                !Task.isCancelled
                    && [track.metadata.title, track.metadata.artist, track.metadata.album].contains {
                        $0.localizedStandardContains(text)
                    }
            }
        let ids = Set(rows.map(\.itemID))
        return (rows, ids, ids.intersection(selected).count)
    }

    func toggle(_ id: UInt64) {
        guard !busy, visible.contains(id) else { return }
        if selected.remove(id) == nil {
            selected.insert(id)
            selectedCount += 1
        } else {
            selectedCount -= 1
        }
    }

    func toggleAll() async {
        guard !busy else { return }
        let remove = all
        busy = true
        let token = UUID()
        request = token
        let result = await Self.update(selected, visible, remove)
        guard token == request else { return }
        selected = result
        selectedCount = remove ? 0 : visible.count
        busy = false
    }

    @concurrent private static func update(_ selected: Set<UInt64>, _ visible: Set<UInt64>, _ remove: Bool) async
        -> Set<UInt64>
    {
        remove ? selected.subtracting(visible) : selected.union(visible)
    }
}

@MainActor
final class ImportWakeLock {
    private var previous: Bool?
    func setActive(_ active: Bool) {
        let app = UIApplication.shared
        if active {
            if previous == nil { previous = app.isIdleTimerDisabled }
            app.isIdleTimerDisabled = true
        } else if let previous {
            app.isIdleTimerDisabled = previous
            self.previous = nil
        }
    }
}

private struct ImportAwake: ViewModifier {
    let importing: Bool
    @State private var wakeLock = ImportWakeLock()

    func body(content: Content) -> some View {
        content.onChange(of: importing, initial: true) { _, active in wakeLock.setActive(active) }
            .onDisappear { wakeLock.setActive(false) }
    }
}

extension View {
    func awakeDuringImport(_ importing: Bool) -> some View { modifier(ImportAwake(importing: importing)) }
}
