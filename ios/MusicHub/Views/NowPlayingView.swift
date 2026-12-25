import SwiftUI

struct NowPlayingView: View {
    let session: HubSession
    @Environment(\.dismiss) private var dismiss
    @Environment(\.dynamicTypeSize) private var type
    @State private var queue = false
    @State private var scrollable = false

    var body: some View {
        @Bindable var playback = session.playback
        let now = playback.now
        GeometryReader { geo in
            let width = min(geo.size.width - 44, max(160, geo.size.height * artworkFraction))
            ScrollView {
                VStack(spacing: geo.size.height < 800 ? 8 : 12) {
                    Button {
                        dismiss()
                    } label: {
                        Capsule().fill(.white.opacity(0.55)).frame(width: 42, height: 5)
                            .frame(width: 80, height: 32).contentShape(.rect)
                    }.accessibilityLabel("Close Now Playing")
                    ArtworkView(source: now.song.flatMap { session.artwork.source(for: $0) }, radius: 20)
                        .frame(width: width).shadow(color: .black.opacity(0.34), radius: 22, y: 14)
                    Spacer(minLength: 0)
                    metadata(now)
                    Scrubber(playback: playback)
                    Spacer(minLength: 0)
                    HStack(spacing: 46) {
                        Button {
                            playback.control(.previous)
                        } label: {
                            TransportLabel(title: "Previous", symbol: "backward.fill")
                        }
                        .disabled(now.starting || now.state == .failed)
                        PlayButton(session: session, large: true).font(.system(size: 48)).frame(width: 62, height: 68)
                        Button {
                            playback.control(.next)
                        } label: {
                            TransportLabel(title: "Next", symbol: "forward.fill")
                        }
                        .disabled(now.starting || now.state == .failed)
                    }.font(.system(size: 31))
                    Spacer(minLength: 0)
                    HStack {
                        AirPlayButton().frame(width: 48, height: 48)
                        Spacer()
                        Button {
                            queue = true
                        } label: {
                            TransportLabel(title: "Up Next", symbol: "list.bullet")
                        }
                        .labelStyle(.iconOnly).frame(width: 48, height: 48)
                    }.font(.title2)
                }
                .padding(.horizontal, 22).padding(.bottom, 8)
                .frame(minHeight: geo.size.height)
            }.scrollBounceBehavior(.basedOnSize)
                .onScrollGeometryChange(for: Bool.self) { geometry in
                    geometry.contentSize.height > geometry.containerSize.height + 1
                } action: { _, value in
                    scrollable = value
                }
        }
        .background {
            GeometryReader { proxy in
                ArtworkView(source: now.song.flatMap { session.artwork.source(for: $0) })
                    .frame(width: proxy.size.width)
                    .scaleEffect(3).blur(radius: 65)
                    .frame(width: proxy.size.width, height: proxy.size.height)
                    .overlay(
                        LinearGradient(
                            colors: [.black.opacity(0.32), .black.opacity(0.76)], startPoint: .top, endPoint: .bottom)
                    )
                    .clipped()
            }.ignoresSafeArea()
        }
        .simultaneousGesture(
            DragGesture(minimumDistance: 30).onEnded { value in
                if !scrollable && value.translation.height > 90 && abs(value.translation.width) < 60 { dismiss() }
            }
        )
        .foregroundStyle(.white).tint(.white).preferredColorScheme(.dark)
        .failureAlert("Playback", $playback.controlError)
        .sheet(isPresented: $queue) {
            NavigationStack {
                List(Array(playback.upcoming.enumerated()), id: \.offset) {
                    SongRow(song: $0.element).musicRow()
                }
                .overlay {
                    if playback.upcoming.isEmpty {
                        ContentUnavailableView("End of queue", systemImage: "list.bullet")
                    }
                }
                .navigationTitle("Up Next")
                .toolbar { Button("Done") { queue = false } }
            }
        }
    }

    private var artworkFraction: CGFloat {
        if type.isAccessibilitySize { return 0.27 }
        return type >= .xxLarge ? 0.36 : 0.50
    }

    private func metadata(_ now: NowPlaying) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack {
                VStack(alignment: .leading, spacing: 4) {
                    TrackTitle(title: now.displayTitle)
                    Text(
                        now.state == .failed
                            ? now.message : now.state == .waitingForAudio ? "Waiting for audio…" : now.displayArtist
                    )
                    .font(.title3).foregroundStyle(.white.opacity(0.85))
                    .lineLimit(2, reservesSpace: true)
                }
                .contextMenu {
                    Text(now.displayTitle)
                    Text(now.displayArtist)
                    if let album = now.song?.album, !album.isEmpty { Text(album) }
                }
                SourceIcon(provider: now.provider)
                if let song = now.song {
                    if session.songs.supported == true {
                        KeepButton(song: song, session: session).id(song.id).playerAction()
                    }
                    AddToPlaylistMenu(song: song, session: session).id(song.id)
                        .playerAction()
                }
            }
        }
    }
}

private struct TrackTitle: View {
    let title: String
    var body: some View {
        ViewThatFits(in: .vertical) {
            Text(title).fixedSize(horizontal: false, vertical: true)
            Text(title).lineLimit(2).fixedSize(horizontal: false, vertical: true)
                .mask {
                    VStack(spacing: 0) {
                        Color.white
                        LinearGradient(
                            stops: [.init(color: .white, location: 0.82), .init(color: .clear, location: 1)],
                            startPoint: .leading, endPoint: .trailing)
                    }
                }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .frame(height: lineHeight * 2, alignment: .bottomLeading)
        .font(.title2.bold())
    }
    @ScaledMetric(relativeTo: .title2) private var lineHeight: CGFloat = 29
}

struct MiniPlayer: View {
    let session: HubSession

    var body: some View {
        let playback = session.playback
        HStack {
            Button {
                playback.presented = true
            } label: {
                HStack {
                    ArtworkView(source: playback.now.song.flatMap { session.artwork.source(for: $0) }).frame(width: 38)
                    VStack(alignment: .leading, spacing: 1) {
                        Text(playback.now.displayTitle).font(.subheadline.weight(.semibold))
                        Text(playback.now.displayArtist).font(.caption).foregroundStyle(.secondary)
                    }.lineLimit(1).dynamicTypeSize(...DynamicTypeSize.xxLarge)
                    Spacer()
                }.frame(minHeight: 44).contentShape(.rect)
            }.accessibilityHint("Opens Now Playing")
            PlayButton(session: session).font(.title3)
            if !playback.now.starting && playback.now.state != .failed {
                Button {
                    playback.control(.next)
                } label: {
                    TransportLabel(title: "Next", symbol: "forward.fill")
                }
            }
        }.padding(.horizontal).buttonStyle(.plain)
    }
}

private extension View {
    func playerAction() -> some View {
        labelStyle(.iconOnly).buttonStyle(.plain).font(.title3)
            .frame(width: 44, height: 44).contentShape(.circle).glassEffect(.regular.interactive(), in: .circle)
    }
}
