import SwiftUI

/// Fixed-size, predecoded thumbnails. Only the parent transform moves while the wall drifts.
struct AlbumWall: View {
    let step: AppModel.Step
    let covers: PersonalCovers
    @Environment(\.accessibilityReduceMotion) private var reduced
    @Environment(\.scenePhase) private var phase
    private let base = Color(uiColor: .systemBackground)
    @State private var drift = false
    private var open: Bool { step == .welcome || step == .denied || step == .reveal }
    private var landing: Bool { step == .landing }

    var body: some View {
        GeometryReader { geo in
            let edge = max(geo.size.width * 0.36, geo.size.height * 0.165)
            let active = phase == .active && !reduced && !landing
            ZStack {
                Color(uiColor: .systemBackground)
                VStack(spacing: 9) {
                    ForEach(0..<7, id: \.self) { row in
                        HStack(spacing: 9) {
                            ForEach(0..<5, id: \.self) { column in
                                let index = row * 5 + column
                                WallTile(
                                    index: index, image: covers.tile(row, column)?.image,
                                    delay: Double(row + column) * 0.16
                                )
                                .frame(width: edge, height: edge)
                            }
                        }
                    }
                }
                .rotation3DEffect(.degrees(open ? 9 : 4), axis: (x: 1, y: -0.4, z: 0), perspective: 0.44)
                .rotationEffect(.degrees(tilt))
                .scaleEffect(landing ? 0.5 : (open ? 1 : 0.84))
                .offset(x: drift ? 20 : -12, y: (drift ? 26 : -22) - geo.size.height * 0.13)
                .opacity(landing ? 0 : 1)
                .onChange(of: active, initial: true) { _, moving in
                    withAnimation(moving ? .easeInOut(duration: 15).repeatForever() : nil) { drift = moving }
                }
                LinearGradient(
                    stops: [
                        .init(color: .clear, location: 0),
                        .init(color: .clear, location: open ? 0.46 : 0.28),
                        .init(color: base.opacity(0.98), location: open ? 0.74 : 0.63),
                        .init(color: base, location: 1),
                    ], startPoint: .top, endPoint: .bottom)
            }.frame(width: geo.size.width, height: geo.size.height).clipped()
                .overlay(alignment: .top) {
                    LinearGradient(
                        stops: [
                            .init(color: .black.opacity(0.74), location: 0),
                            .init(color: .black.opacity(0.56), location: 0.4),
                            .init(color: .clear, location: 1),
                        ], startPoint: .top, endPoint: .bottom
                    ).frame(height: 108)
                }
        }.ignoresSafeArea().allowsHitTesting(false).accessibilityHidden(true)
    }

    private var tilt: Double {
        switch step {
        case .welcome, .denied: -13
        case .reveal: -11
        case .playlists: -5
        case .locked: -3
        case .landing: 0
        default: -7
        }
    }
}

private struct WallTile: View {
    let index: Int
    let image: UIImage?
    let delay: Double
    @Environment(\.accessibilityReduceMotion) private var reduced
    @State private var turned = false

    var body: some View {
        ZStack {
            Sleeve(index: index).opacity(turned ? 0 : 1)
                .rotation3DEffect(.degrees(turned && !reduced ? -105 : 0), axis: (0, 1, 0))
            if let image {
                Image(uiImage: image).resizable().scaledToFill()
                    .rotation3DEffect(.degrees(turned || reduced ? 0 : 100), axis: (0, 1, 0))
                    .opacity(turned ? 1 : 0)
            }
        }.clipShape(.rect(cornerRadius: 9))
            .shadow(color: .black.opacity(0.25), radius: 5, y: 4)
            .onChange(of: image != nil, initial: true) { _, show in
                withAnimation(reduced || !show ? nil : .easeInOut(duration: 0.66).delay(delay)) { turned = show }
            }
    }
}

/// Original miniature sleeves, drawn once per tile with a common 100-point coordinate space.
struct Sleeve: View {
    let index: Int
    private static let palettes: [[UInt32]] = [
        [0x120d44, 0x9661ff, 0xff98ca], [0xff371f, 0xff9964, 0x391539],
        [0x003438, 0x18c59a, 0xf8f3a5], [0x151a47, 0x3073fb, 0x9afcf4],
        [0x4c162b, 0xe03376, 0xffdf78], [0xfc9737, 0xfed696, 0xae3017],
        [0x190c35, 0x9a237d, 0x54e2ff], [0xf4e4c0, 0xff7851, 0x233856],
        [0x071627, 0x145a88, 0x93d9bf], [0x27171a, 0x984117, 0xffaf56],
        [0x1e0c2e, 0xda3442, 0xff9f98], [0x00204b, 0x6484ec, 0xffedd7],
    ]
    var body: some View {
        Canvas { ctx, size in
            let palette = Self.palettes[(index * 7 + 4 * (index / 5)) % Self.palettes.count].map { hex in
                Color(
                    red: Double(hex >> 16) / 255, green: Double((hex >> 8) & 255) / 255, blue: Double(hex & 255) / 255)
            }
            ctx.scaleBy(x: size.width / 100, y: size.height / 100)
            let bounds = CGRect(x: 0, y: 0, width: 100, height: 100)
            let ink = palette[2]
            let gradient = GraphicsContext.Shading.linearGradient(
                Gradient(colors: palette), startPoint: .zero,
                endPoint: CGPoint(x: 94, y: 120))
            ctx.fill(Path(bounds), with: gradient)
            switch (index + index / 5 * 2) % 6 {
            case 0:
                for i in 0..<25 {
                    var ring = Path(ellipseIn: bounds.insetBy(dx: CGFloat(i) * 1.8, dy: CGFloat(i) * 1.8))
                    ring = ring.offsetBy(dx: -16, dy: 17)
                    ctx.stroke(ring, with: .color(ink.opacity(0.82)), lineWidth: 1)
                }
            case 1:
                ctx.fill(Path(ellipseIn: CGRect(x: 35, y: 15, width: 48, height: 48)), with: .color(ink))
                for i in 0..<5 {
                    let y = 42 + CGFloat(i) * 10
                    var hill = Path()
                    hill.move(to: CGPoint(x: 0, y: y))
                    for x in 0...100 {
                        let wave = sin(Double(x) * 0.06 + Double(i)) * 10 + cos(Double(x) * 0.15) * 2
                        hill.addLine(to: CGPoint(x: Double(x), y: y + wave))
                    }
                    hill.addLines([CGPoint(x: 100, y: 100), CGPoint(x: 0, y: 100)])
                    ctx.fill(hill, with: .color(palette[0].opacity(0.34 + Double(i) * 0.14)))
                }
            case 2:
                for i in 0..<19 {
                    let y = CGFloat(i) * 4.4
                    var line = Path()
                    line.move(to: CGPoint(x: 0, y: y))
                    line.addCurve(
                        to: CGPoint(x: 100, y: y + 12), control1: CGPoint(x: 45, y: y + 75),
                        control2: CGPoint(x: 58, y: y - 66))
                    ctx.stroke(line, with: .color(ink), lineWidth: 1.9)
                }
            case 3:
                ctx.translateBy(x: 50, y: 50)
                for _ in 0..<16 {
                    ctx.rotate(by: .degrees(22.5))
                    ctx.fill(Path(ellipseIn: CGRect(x: 3, y: -5, width: 42, height: 11)), with: gradient)
                }
            case 4:
                for i in 0..<8 {
                    let x = CGFloat(i) * 13
                    ctx.fill(
                        Path(CGRect(x: x, y: 0, width: 11, height: 100)),
                        with: .linearGradient(
                            Gradient(colors: [ink, palette[0], palette[1]]),
                            startPoint: CGPoint(x: x, y: Double(i) * 6 - 28),
                            endPoint: CGPoint(x: x + 14, y: 110)))
                }
            default:
                ctx.fill(
                    Path(ellipseIn: bounds.insetBy(dx: 11, dy: 11)),
                    with: .radialGradient(
                        Gradient(colors: [palette[0], ink, palette[1], palette[0]]), center: CGPoint(x: 42, y: 37),
                        startRadius: 0, endRadius: 52))
                for i in 0..<17 {
                    ctx.stroke(
                        Path(ellipseIn: bounds.insetBy(dx: 11 + CGFloat(i) * 1.5, dy: 11 + CGFloat(i) * 1.5)),
                        with: .color(.white.opacity(0.3)), lineWidth: 0.5)
                }
            }
        }
    }
}
