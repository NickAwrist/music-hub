import SwiftUI

extension CoverImage {
    @concurrent static func thumbnail(_ data: Data) async -> UIImage? {
        guard let source = CGImageSourceCreateWithData(data as CFData, nil),
            let cg = CGImageSourceCreateThumbnailAtIndex(
                source, 0,
                [
                    kCGImageSourceThumbnailMaxPixelSize: 4096,
                    kCGImageSourceCreateThumbnailFromImageAlways: true,
                    kCGImageSourceCreateThumbnailWithTransform: true,
                ] as CFDictionary)
        else { return nil }
        return UIImage(cgImage: cg)
    }
}

struct CropCover: View {
    let image: UIImage
    let errors: ErrorHandler
    let save: (Data) -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var offset = CGSize.zero
    @State private var zoom: CGFloat = 1
    @GestureState private var movement = CGSize.zero
    @GestureState private var pinch: CGFloat = 1
    @State private var busy = false
    @State private var problem: String?

    var body: some View {
        NavigationStack {
            VStack(spacing: 24) {
                GeometryReader { geo in
                    let side = min(geo.size.width, geo.size.height)
                    let factor = min(5, max(1, zoom * pinch))
                    let size = scaled(factor)
                    let shift = position(movement, side: side, scale: factor)
                    Image(uiImage: image).resizable()
                        .frame(width: size.width * side, height: size.height * side)
                        .offset(x: shift.width * side, y: shift.height * side)
                        .frame(width: side, height: side).clipped()
                        .overlay {
                            ForEach(1...2, id: \.self) { i in
                                Rectangle().frame(width: 0.6).offset(x: side * (CGFloat(i) / 3 - 0.5))
                                Rectangle().frame(height: 0.6).offset(y: side * (CGFloat(i) / 3 - 0.5))
                            }
                        }.foregroundStyle(.white.opacity(0.6)).contentShape(.rect)
                        .gesture(
                            DragGesture().updating($movement) { value, state, _ in state = value.translation }
                                .onEnded { offset = position($0.translation, side: side, scale: zoom) }
                        )
                        .simultaneousGesture(
                            MagnifyGesture().updating($pinch) { value, state, _ in state = value.magnification }
                                .onEnded { zoom = min(5, max(1, zoom * $0.magnification)) }
                        )
                        .accessibilityLabel("Cover position")
                        .accessibilityAction(named: "Move Left") { shiftBy(-0.1, 0) }
                        .accessibilityAction(named: "Move Right") { shiftBy(0.1, 0) }
                        .accessibilityAction(named: "Move Up") { shiftBy(0, -0.1) }
                        .accessibilityAction(named: "Move Down") { shiftBy(0, 0.1) }
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                }
                HStack {
                    Image(systemName: "minus.magnifyingglass").accessibilityHidden(true)
                    Slider(value: $zoom, in: 1...5).accessibilityLabel("Zoom")
                    Image(systemName: "plus.magnifyingglass").accessibilityHidden(true)
                }.padding(.horizontal, 24)
                Button("Reset") {
                    zoom = 1
                    offset = .zero
                }.padding(.bottom)
            }.onChange(of: zoom) { _, scale in offset = position(.zero, side: 1, scale: scale) }
                .navigationTitle("Crop Cover").navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
                    ToolbarItem(placement: .confirmationAction) {
                        Button("Use Photo") {
                            busy = true
                            Task {
                                defer { busy = false }
                                if let data = await CoverImage.jpeg(image, side: 1200, zoom: zoom, offset: offset) {
                                    save(data)
                                    dismiss()
                                } else {
                                    problem =
                                        errors.handle(HubError(.photoUnavailable), during: "Cropping photo").sentence
                                }
                            }
                        }
                    }
                }.disabled(busy).interactiveDismissDisabled(busy).failureAlert("Photo not saved", $problem)
        }
    }

    private func scaled(_ scale: CGFloat) -> CGSize {
        let ratio = scale / min(image.size.width, image.size.height)
        return CGSize(width: image.size.width * ratio, height: image.size.height * ratio)
    }

    private func shiftBy(_ x: CGFloat, _ y: CGFloat) {
        offset = position(CGSize(width: x, height: y), side: 1, scale: zoom)
    }

    private func position(_ translation: CGSize, side: CGFloat, scale: CGFloat) -> CGSize {
        let size = scaled(scale)
        let x = (size.width - 1) / 2
        let y = (size.height - 1) / 2
        return CGSize(
            width: max(-x, min(x, offset.width + translation.width / max(1, side))),
            height: max(-y, min(y, offset.height + translation.height / max(1, side))))
    }
}
