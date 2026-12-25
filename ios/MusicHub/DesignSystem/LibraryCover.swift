import SwiftUI

struct LibraryCover: View {
    let id: String
    let session: HubSession
    var size: CGFloat = 56
    @Environment(\.scenePhase) private var phase
    @State private var cover: (String, [ArtworkSource])?

    var body: some View {
        CoverGrid(covers: cover?.0 == id ? cover?.1 ?? [] : [])
            .frame(width: size, height: size)
            .task(id: phase == .active ? id : nil) {
                guard phase == .active else { return }
                do {
                    let source = try await session.library.covers(id)
                    if !Task.isCancelled { cover = (id, source) }
                } catch {
                    if !Task.isCancelled { session.errors.handle(error, during: "Loading playlist artwork") }
                }
            }
    }
}
