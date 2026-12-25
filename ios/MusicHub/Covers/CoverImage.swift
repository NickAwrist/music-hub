import UIKit

enum CoverImage {
    @concurrent static func jpeg(_ image: UIImage, side: CGFloat, zoom: CGFloat = 1, offset: CGSize = .zero) async
        -> Data?
    {
        let format = UIGraphicsImageRendererFormat()
        format.scale = 1
        format.opaque = true
        let scale = side * zoom / min(image.size.width, image.size.height)
        let width = image.size.width * scale
        let height = image.size.height * scale
        let square = UIGraphicsImageRenderer(size: CGSize(width: side, height: side), format: format).image { _ in
            image.draw(
                in: CGRect(
                    x: (side - width) / 2 + offset.width * side, y: (side - height) / 2 + offset.height * side,
                    width: width, height: height))
        }
        for quality in [0.88, 0.72, 0.55] {
            if let data = square.jpegData(compressionQuality: quality), data.count <= 2 << 20 { return data }
        }
        return nil
    }
}
