import SwiftUI

extension Provider {
    var icon: (image: Image, label: String) {
        switch self {
        // https://tools.applemediaservices.com/api/badges/app-icon-music/standard/en-us
        case .appleMusic: (Image("AppleMusic"), "Apple Music")
        case .localFile: (Image(systemName: "internaldrive"), "Local file")
        case .spotify: (Image(systemName: "dot.radiowaves.right"), "Spotify")
        case .unspecified, .UNRECOGNIZED: (Image(systemName: "questionmark.circle"), "Unknown source")
        }
    }
}

struct SourceIcon: View {
    let provider: Provider
    @ScaledMetric var size: CGFloat = 18

    var body: some View {
        provider.icon.image.resizable().scaledToFit().frame(width: size, height: size)
            .accessibilityLabel(provider.icon.label)
    }
}
