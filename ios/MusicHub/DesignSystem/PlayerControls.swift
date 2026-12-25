import AVKit
import SwiftUI

struct AirPlayButton: UIViewRepresentable {
    func makeUIView(context: Context) -> AVRoutePickerView {
        let view = AVRoutePickerView()
        view.tintColor = .white
        return view
    }

    func updateUIView(_ uiView: AVRoutePickerView, context: Context) {}
}

struct TransportLabel: View {
    let title: LocalizedStringKey
    let symbol: String

    var body: some View {
        Label(title, systemImage: symbol).labelStyle(.iconOnly)
            .frame(minWidth: 44, minHeight: 44).contentShape(.rect)
    }
}

struct PlayButton: View {
    let session: HubSession
    var large = false

    var body: some View {
        let playback = session.playback
        let now = playback.now
        Group {
            if now.starting {
                ProgressView().controlSize(large ? .large : .regular).scaleEffect(large ? 1.35 : 1).accessibilityLabel(
                    "Loading")
            } else if now.state == .failed {
                Button {
                    playback.retry(using: session.client)
                } label: {
                    TransportLabel(title: "Retry", symbol: "arrow.clockwise")
                }
            } else {
                let playing = now.state == .playing
                Button {
                    playback.control(playing ? .pause : .resume)
                } label: {
                    TransportLabel(title: playing ? "Pause" : "Play", symbol: playing ? "pause.fill" : "play.fill")
                }
            }
        }
    }
}

struct Scrubber: View {
    let playback: Playback
    @Environment(\.scenePhase) private var phase
    @Environment(\.accessibilityReduceMotion) private var reduced
    @GestureState private var drag: Double?
    @State private var track: NowPlaying?
    @State private var feedback = 0

    var body: some View {
        let now = playback.now
        let enabled = now.duration > 0 && (now.state == .playing || now.state == .paused)
        TimelineView(.animation(minimumInterval: 0.2, paused: phase != .active || now.state != .playing || drag != nil))
        { time in
            let elapsed = drag ?? now.elapsed(at: time.date)
            VStack(spacing: 0) {
                GeometryReader { proxy in
                    let width = max(1, proxy.size.width)
                    Capsule().fill(.white.opacity(0.27))
                        .overlay(alignment: .leading) {
                            Capsule().fill(.white).frame(width: width * elapsed / max(1, now.duration))
                        }
                        .frame(height: drag == nil ? 5 : 12)
                        .animation(reduced ? nil : .easeOut(duration: 0.15), value: drag != nil)
                        .frame(height: 44).contentShape(.rect)
                        .gesture(
                            DragGesture(minimumDistance: 0)
                                .updating($drag) { value, position, _ in
                                    position = now.duration * min(1, max(0, value.location.x / width))
                                }
                                .onChanged { _ in if track == nil { track = now } }
                                .onEnded { value in
                                    if let track { playback.seek(now.duration * value.location.x / width, for: track) }
                                    track = nil
                                    feedback += 1
                                })
                }.frame(height: 44)
                HStack {
                    Text(clockText(elapsed))
                    Spacer()
                    Text(now.duration > 0 ? "−" + clockText(max(0, now.duration - elapsed)) : "–:––")
                }.font(.caption.monospacedDigit()).foregroundStyle(.white.opacity(0.82))
            }
            .accessibilityElement(children: .ignore)
            .accessibilityLabel("Playback position")
            .accessibilityValue("\(clockText(elapsed)) of \(clockText(now.duration))")
            .accessibilityAdjustableAction { direction in
                playback.seek(elapsed + (direction == .increment ? 10 : -10), for: now)
            }
            .disabled(!enabled)
        }.sensoryFeedback(.impact(weight: .light), trigger: feedback)
    }
}
