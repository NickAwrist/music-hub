import SwiftUI

struct ScanCorners: View {
    var body: some View {
        GeometryReader { geo in
            let side = min(geo.size.width, geo.size.height) * 0.64
            ZStack {
                ForEach(0..<4, id: \.self) { index in
                    Path { path in
                        path.move(to: CGPoint(x: 0, y: 30))
                        path.addLine(to: CGPoint(x: 0, y: 12))
                        path.addQuadCurve(to: CGPoint(x: 12, y: 0), control: .zero)
                        path.addLine(to: CGPoint(x: 30, y: 0))
                    }.stroke(.white, style: StrokeStyle(lineWidth: 4, lineCap: .round))
                        .frame(width: side, height: side).rotationEffect(.degrees(Double(index) * 90))
                }
            }.shadow(radius: 3).position(x: geo.size.width / 2, y: geo.size.height / 2)
        }.allowsHitTesting(false).accessibilityHidden(true)
    }
}

#if DEBUG && targetEnvironment(simulator)
    struct DeskCamera: View {
        var body: some View {
            GeometryReader { proxy in
                let size = proxy.size
                ZStack {
                    LinearGradient(
                        colors: [.brown, .orange.opacity(0.5)], startPoint: .topLeading, endPoint: .bottomTrailing)
                    VStack(spacing: 0) {
                        VStack(alignment: .leading, spacing: 8) {
                            HStack {
                                ForEach([Color.red, .yellow, .green], id: \.self) { color in
                                    Circle().fill(color).frame(width: 7, height: 7)
                                }
                                Spacer()
                                Text("Terminal").foregroundStyle(.secondary)
                                Spacer()
                            }
                            Text("$ hub pair").foregroundStyle(.mint)
                            Canvas { context, rect in
                                let unit = rect.width / 27
                                func dot(_ x: Int, _ y: Int, _ count: Int, _ black: Bool) {
                                    let square = CGRect(
                                        x: CGFloat(x) * unit, y: CGFloat(y) * unit,
                                        width: CGFloat(count) * unit, height: CGFloat(count) * unit)
                                    context.fill(Path(square), with: .color(black ? .black : .white))
                                }
                                dot(0, 0, 27, false)
                                for x in 2...24 {
                                    for y in 2...24 where (x * y + 13 * x + 17 * y + x * x * y) % 23 < 11 {
                                        dot(x, y, 1, true)
                                    }
                                }
                                for (x, y) in [(2, 2), (18, 2), (2, 18)] {
                                    dot(x, y, 7, true)
                                    dot(x + 1, y + 1, 5, false)
                                    dot(x + 2, y + 2, 3, true)
                                }
                            }.frame(width: size.height * 0.50, height: size.height * 0.50).frame(maxWidth: .infinity)
                        }.font(.system(size: 11, design: .monospaced)).foregroundStyle(.white)
                            .padding(12).background(Color(white: 0.09), in: .rect(cornerRadius: 9))
                            .padding(12).background(.black, in: .rect(cornerRadius: 16))
                        RoundedRectangle(cornerRadius: 6).fill(.gray.gradient)
                            .frame(width: size.width * 0.96, height: 10)
                    }.frame(width: size.width * 0.83).shadow(radius: 10)
                        .rotationEffect(.degrees(-5)).offset(y: -16)
                }.frame(width: size.width, height: size.height)
            }.accessibilityLabel("Simulated camera")
        }
    }
#endif
