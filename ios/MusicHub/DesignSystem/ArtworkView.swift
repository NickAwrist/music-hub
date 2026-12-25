import SwiftUI

@MainActor
final class ArtworkLoader {
    static let shared = ArtworkLoader()
    private let images = NSCache<NSString, UIImage>()
    private let session: URLSession

    private init() {
        images.totalCostLimit = 48 * 1024 * 1024
        let config = URLSessionConfiguration.default
        config.urlCache = URLCache(memoryCapacity: 8 << 20, diskCapacity: 160 << 20, diskPath: "Covers")
        config.requestCachePolicy = .returnCacheDataElseLoad
        session = URLSession(configuration: config)
    }

    func key(_ source: ArtworkSource, _ size: Int, server: URL?) -> NSString {
        switch source {
        case .remote(let url):
            let origin = url.scheme == nil ? server?.absoluteString ?? "unpaired" : "public"
            return "\(origin):\(url.cover(pixels: size).absoluteString):\(size)" as NSString
        case .library(let id): return "library:\(id):\(size)" as NSString
        }
    }

    func cached(_ source: ArtworkSource, pixels: Int, server: URL?) -> UIImage? {
        images.object(forKey: key(source, pixels, server: server))
    }

    func load(_ source: ArtworkSource, pixels size: Int, pairing: Pairing? = nil) async throws -> UIImage? {
        if let image = cached(source, pixels: size, server: pairing?.address) { return image }
        let image: UIImage?
        switch source {
        case .remote(let url):
            guard let request = CoverRequest.make(url.cover(pixels: size), pairing: pairing) else { return nil }
            let (data, response) = try await session.data(
                for: request, delegate: url.scheme == nil ? NoCoverRedirect() : nil)
            guard (response as? HTTPURLResponse)?.statusCode == 200 else { return nil }
            try Task.checkCancellation()
            image = await Self.decode(data, pixels: size)
        case .library(let id):
            image = try await LibraryImages.shared.image(for: id, pixels: size)
        }
        try Task.checkCancellation()
        guard let ready = image else { return nil }
        if let pixels = ready.cgImage {
            images.setObject(
                ready, forKey: key(source, size, server: pairing?.address), cost: pixels.bytesPerRow * pixels.height)
        }
        return ready
    }

    @concurrent private static func decode(_ data: Data, pixels: Int) async -> UIImage? {
        guard let source = CGImageSourceCreateWithData(data as CFData, nil),
            let cg = CGImageSourceCreateThumbnailAtIndex(
                source, 0,
                [
                    kCGImageSourceThumbnailMaxPixelSize: pixels,
                    kCGImageSourceCreateThumbnailFromImageAlways: true,
                    kCGImageSourceCreateThumbnailWithTransform: true,
                    kCGImageSourceShouldCacheImmediately: true,
                ] as CFDictionary)
        else { return nil }
        return UIImage(cgImage: cg)
    }
}

struct ArtworkView: View {
    let source: ArtworkSource?
    var radius: CGFloat = 8
    @Environment(\.scenePhase) private var phase
    @Environment(\.displayScale) private var scale
    @Environment(AppModel.self) private var model
    private struct Request: Equatable {
        let source: ArtworkSource?
        let pixels: Int
        let server: URL?
    }
    @State private var loaded: (Request, UIImage)?

    var body: some View {
        Color.clear.aspectRatio(1, contentMode: .fit).overlay {
            GeometryReader { proxy in
                let size = proxy.size.width
                let pixels = Int(ceil(size * scale))
                let request = Request(source: source, pixels: pixels, server: model.pairing?.address)
                ZStack {
                    if let source,
                        let image = loaded?.0 == request
                            ? loaded?.1 : ArtworkLoader.shared.cached(source, pixels: pixels, server: request.server)
                    {
                        Image(uiImage: image).resizable().aspectRatio(
                            contentMode: image.size.width == image.size.height ? .fit : .fill
                        ).frame(width: size, height: size).clipped()
                    } else {
                        Image("Speaker").resizable().scaledToFill()
                    }
                }
                .frame(width: size, height: size)
                .task(id: phase == .active ? request : nil) {
                    guard phase == .active, let source, pixels > 0 else { return }
                    do {
                        if let image = try await ArtworkLoader.shared.load(
                            source, pixels: pixels, pairing: model.pairing), !Task.isCancelled
                        {
                            loaded = (request, image)
                        }
                    } catch {
                        if !Task.isCancelled { model.session?.errors.handle(error, during: "Loading artwork") }
                    }
                }
            }
        }
        .clipShape(.rect(cornerRadius: radius))
        .accessibilityHidden(true)
    }
}

extension URL {
    private var isOnAppleCDN: Bool { host()?.hasSuffix(".mzstatic.com") == true }

    /// The same for one picture, which Apple serves at multiple sizes and CDN hosts.
    var coverKey: String { isOnAppleCDN ? deletingLastPathComponent().path : absoluteString }

    func cover(pixels: Int) -> URL {
        guard isOnAppleCDN, pixels > 0 else { return self }
        let filename = lastPathComponent.replacing(/^\d+x\d+/, with: "\(pixels)x\(pixels)")
        return deletingLastPathComponent().appending(path: filename)
    }
}

extension Song {
    var artworkURL: URL? {
        #if DEBUG && targetEnvironment(simulator)
            if DemoRail.enabled && CommandLine.arguments.contains("-missing") { return nil }
        #endif
        if !coverURL.isEmpty { return URL(string: coverURL) }
        return sources.lazy.compactMap { $0.artworkURL.isEmpty ? nil : URL(string: $0.artworkURL) }.first
    }
    var provider: Provider { sources.first?.provider ?? .unspecified }
}

struct PlaylistCover: View {
    var songs: [Song]
    var custom: String = ""
    @Environment(AppModel.self) private var model
    static func covers(_ songs: [Song], artwork: LibraryArtwork? = nil) -> [ArtworkSource] {
        var albums = Set<String>()
        var seen = Set<String>()
        var covers: [ArtworkSource] = []
        for song in songs {
            guard let source = artwork?.source(for: song) ?? song.artworkURL.map(ArtworkSource.remote) else { continue }
            // Different editions of an album can have separate artwork IDs.
            guard song.album.isEmpty || albums.insert(song.album.lowercased()).inserted else { continue }
            let key: String
            switch source {
            case .library(let id): key = "library:\(id)"
            case .remote(let url): key = url.coverKey
            }
            guard seen.insert(key).inserted else { continue }
            covers.append(source)
            if covers.count == 4 { return covers }
        }
        return Array(covers.prefix(1))
    }

    var body: some View {
        let covers =
            !custom.isEmpty
            ? URL(string: custom).map { [ArtworkSource.remote($0)] } ?? []
            : Self.covers(songs, artwork: model.session?.artwork)
        CoverGrid(covers: covers)
    }
}

struct CoverGrid: View {
    let covers: [ArtworkSource]
    var body: some View {
        Group {
            if covers.count == 4 {
                VStack(spacing: 0) {
                    ForEach(0..<2) { row in
                        HStack(spacing: 0) {
                            ForEach(0..<2) { col in ArtworkView(source: covers[row * 2 + col], radius: 0) }
                        }
                    }
                }
            } else {
                ArtworkView(source: covers.first, radius: 0)
            }
        }.clipShape(.rect(cornerRadius: 12)).accessibilityHidden(true)
    }
}
