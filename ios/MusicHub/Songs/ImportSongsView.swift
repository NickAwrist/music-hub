import SwiftUI

struct ImportSongsView: View {
    let session: HubSession
    @Environment(\.dismiss) private var dismiss
    @Environment(AppModel.self) private var model
    @State private var tracks: [LibraryTrack]?
    @State private var selection = ImportSelection()
    @State private var text = ""
    @State private var job: SongImport?
    @State private var problem: String?
    @State private var attempt = 0
    @State private var activeTask: Task<Void, Never>?

    var body: some View {
        NavigationStack {
            Group {
                if let tracks {
                    let shown = selection.shown
                    List {
                        HStack {
                            Button(selection.all ? "Deselect All" : "Select All") {
                                Task { await selection.toggleAll() }
                            }.buttonStyle(.borderless)
                            Spacer()
                            Text("\(selection.selected.count.formatted()) selected").foregroundStyle(.secondary)
                        }.listRowSeparator(.hidden)
                        ForEach(shown, id: \.itemID) { track in
                            let chosen = selection.selected.contains(track.itemID)
                            Button {
                                selection.toggle(track.itemID)
                            } label: {
                                HStack {
                                    Image(systemName: chosen ? "checkmark.circle.fill" : "circle")
                                        .accessibilityHidden(true).font(.title2).foregroundStyle(
                                            chosen ? Color.accentColor : .secondary)
                                    SongRow(song: track.preview, artwork: track.source, showsDuration: false)
                                }
                            }.buttonStyle(.plain).accessibilityAddTraits(chosen ? .isSelected : [])
                        }.musicRow(coverWidth: 78)
                    }.listStyle(.plain).disabled(job != nil || selection.busy)
                        .task(id: text) { await selection.filter(tracks, text: text) }
                        .overlay {
                            if tracks.isEmpty {
                                ContentUnavailableView("No songs in Apple Music", systemImage: "music.note")
                            } else if shown.isEmpty {
                                ContentUnavailableView.search(text: text)
                            }
                        }
                        .searchable(text: $text, prompt: "Search Apple Music library")
                        .safeAreaInset(edge: .bottom) { controls(tracks) }
                } else if problem != nil {
                    ContentUnavailableView {
                        Text("Can’t read Apple Music")
                    } description: {
                        Text(problem ?? "")
                    } actions: {
                        Button("Try Again") { attempt += 1 }
                        Link("Open Settings", destination: URL(string: UIApplication.openSettingsURLString)!)
                    }
                } else {
                    ProgressView("Reading Apple Music…")
                }
            }
            .navigationTitle("Add from Apple Music").navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }.disabled(job?.running == true)
                }
            }
            .interactiveDismissDisabled(job?.running == true)
            .awakeDuringImport(job?.running == true)
            .onDisappear { activeTask?.cancel() }
            .task(id: attempt) {
                problem = nil
                if model.musicPermission == .notDetermined { await model.askForMusic() }
                do { tracks = try await session.library.allTracks() } catch {
                    if !Task.isCancelled { problem = session.errors.handle(error, during: "Reading songs").sentence }
                }
            }
        }
    }

    private func controls(_ tracks: [LibraryTrack]) -> some View {
        VStack(spacing: 12) {
            if let job {
                ProgressView(value: Double(job.completed), total: Double(job.tracks.count)) {
                    Text("\(job.completed.formatted()) of \(job.tracks.count.formatted()) songs").font(.headline)
                }
                if let problem { Text(problem).font(.callout) }
                if job.running {
                    Button(job.stopping ? "Stopping…" : "Stop") { job.stop() }.disabled(job.stopping)
                } else {
                    Button("Resume") { start(job) }.primaryAction()
                }
            } else if !selection.selected.isEmpty {
                Button {
                    start(SongImport(tracks.filter { selection.selected.contains($0.itemID) }))
                } label: {
                    Text(
                        selection.selected.count == 1
                            ? "Add 1 Song" : "Add \(selection.selected.count.formatted()) Songs"
                    ).frame(
                        maxWidth: .infinity)
                }.primaryAction().controlSize(.large)
            }
        }.padding().background(.bar)
    }

    private func start(_ batch: SongImport) {
        job = batch
        problem = nil
        activeTask = Task {
            do {
                try await batch.run(send: session.importBatch)
                if batch.completed == batch.tracks.count { dismiss() }
            } catch { problem = session.errors.handle(error, during: "Importing songs").sentence }
        }
    }
}
