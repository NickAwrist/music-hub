import SwiftUI

struct LockedPlayback: View {
    let covers: PersonalCovers
    private var sample: PersonalCovers.Record? { covers.sample }
    @Environment(AppModel.self) private var model
    @Environment(\.accessibilityReduceMotion) private var reduced
    @Environment(\.scenePhase) private var phase
    @State private var playing = false

    var body: some View {
        @Bindable var model = model
        VStack(alignment: .leading, spacing: 15) {
            phone
            SceneTitle("Background Playback")
            Text("Songs you start from your server play here, even while your iPhone is locked.").font(.title3)
            Toggle("Play When Locked", isOn: $model.wantsStayReady).font(.headline)
            if !model.configuring {
                SceneButton(model.session?.songs.supported == false ? "Open Playlists" : "Open My Songs") {
                    model.step = .landing
                }
            }
        }.task(id: phase) {
            guard phase == .active else { return }
            if !reduced { try? await Task.sleep(for: .milliseconds(650)) }
            if !Task.isCancelled { withAnimation(reduced ? nil : .spring(duration: 0.65)) { playing = true } }
        }
    }

    private var phone: some View {
        VStack(spacing: 12) {
            Capsule().fill(.black).frame(width: 85, height: 24)
                .overlay { Image(systemName: "lock.fill").font(.caption2) }
            Text(Date.now.formatted(.dateTime.weekday(.wide).month().day())).font(.subheadline.weight(.medium))
            Text(Date.now.formatted(.dateTime.hour(.defaultDigits(amPM: .omitted)).minute()).replacing(/^0/, with: ""))
                .font(.system(size: 64, weight: .semibold, design: .rounded)).lineLimit(1).minimumScaleFactor(0.58)
                .padding(.top, -14)
            HStack(spacing: 10) {
                Group {
                    if let sample {
                        Image(uiImage: sample.image).resizable().scaledToFill().clipShape(.rect(cornerRadius: 6))
                    } else {
                        Sleeve(index: 7).clipShape(.rect(cornerRadius: 6))
                    }
                }.frame(width: 40, height: 40)
                VStack(alignment: .leading) {
                    Text(sample?.title ?? covers.unillustrated?.title ?? "Evening Light").font(.subheadline.bold())
                        .minimumScaleFactor(0.76)
                    Text(sample?.artist ?? covers.unillustrated?.artist ?? "Piano & strings").font(.caption)
                        .foregroundStyle(.secondary)
                }.lineLimit(1)
                Spacer(minLength: 0)
                Equalizer().scaleEffect(0.72)
            }.padding(10).background(.regularMaterial, in: .rect(cornerRadius: 16))
                .opacity(playing ? 1 : 0).offset(y: playing || reduced ? 0 : 56)
        }
        .padding(.horizontal, 12).padding(.top, 10).padding(.bottom, 78).frame(width: 268)
        .background {
            ZStack {
                if let sample {
                    Image(uiImage: sample.image).resizable().scaledToFill().scaleEffect(1.4).blur(radius: 14)
                } else {
                    Sleeve(index: 7)
                }
                LinearGradient(
                    colors: [.black.opacity(0.45), .indigo.opacity(0.35)], startPoint: .top, endPoint: .bottom)
            }
        }.clipShape(.rect(topLeadingRadius: 38, topTrailingRadius: 38))
        .overlay { UnevenRoundedRectangle(topLeadingRadius: 38, topTrailingRadius: 38).stroke(.black, lineWidth: 6) }
        .overlay {
            UnevenRoundedRectangle(topLeadingRadius: 42, topTrailingRadius: 42).inset(by: -4).stroke(
                .gray.gradient, lineWidth: 2)
        }
        .padding(6).shadow(radius: 16)
        .mask(
            LinearGradient(
                colors: [.black, .clear], startPoint: UnitPoint(x: 0.5, y: 0.77), endPoint: UnitPoint(x: 0.5, y: 0.97))
        )
        .environment(\.colorScheme, .dark).foregroundStyle(.white)
        .dynamicTypeSize(.large).frame(maxWidth: .infinity).accessibilityHidden(true)
    }
}
