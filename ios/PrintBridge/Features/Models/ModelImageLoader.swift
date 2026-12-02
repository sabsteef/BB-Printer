import SwiftUI
import UIKit

/// Loads pictures through the bridge's image proxy (the headers of the bridge session are needed, so a plain
/// AsyncImage cannot do it) and keeps a small memory cache.
enum ModelImageWidth {
    /// The widths the bridge accepts.
    static let allowed = [200, 400, 600, 800, 1200]

    /// The smallest allowed width that covers `points` at the given screen scale.
    static func snap(points: CGFloat, scale: CGFloat = 2) -> Int {
        let pixels = Int((points * scale).rounded(.up))
        return allowed.first { $0 >= pixels } ?? allowed[allowed.count - 1]
    }
}

@MainActor
final class ModelImageLoader {
    private let cache = NSCache<NSString, UIImage>()
    private let fetch: (URL, Int) async throws -> Data
    private var inFlight: [String: Task<UIImage?, Never>] = [:]

    init(fetch: @escaping (URL, Int) async throws -> Data) {
        cache.countLimit = 150
        self.fetch = fetch
    }

    convenience init(gateway: any ModelsGateway) {
        self.init { url, width in try await gateway.call { try await $0.modelImage(url: url, width: width) } }
    }

    private func key(_ url: URL, _ width: Int) -> NSString { "\(width)|\(url.absoluteString)" as NSString }

    func cached(_ url: URL, width: Int = 400) -> UIImage? { cache.object(forKey: key(url, width)) }

    func store(_ image: UIImage, for url: URL, width: Int = 400) { cache.setObject(image, forKey: key(url, width)) }

    func image(for url: URL, width: Int = 400) async -> UIImage? {
        if let hit = cached(url, width: width) { return hit }
        let k = key(url, width) as String
        if let running = inFlight[k] { return await running.value }
        let fetch = fetch
        let task = Task { () -> UIImage? in
            guard let data = try? await fetch(url, width) else { return nil }
            // Decoding happens off the main actor.
            return await Task.detached { UIImage(data: data) }.value
        }
        inFlight[k] = task
        let image = await task.value
        inFlight[k] = nil
        if let image { cache.setObject(image, forKey: key(url, width)) }
        return image
    }
}

private struct ModelImageLoaderKey: EnvironmentKey {
    static let defaultValue: ModelImageLoader? = nil
}

extension EnvironmentValues {
    var modelImageLoader: ModelImageLoader? {
        get { self[ModelImageLoaderKey.self] }
        set { self[ModelImageLoaderKey.self] = newValue }
    }
}

/// A picture from a model, with a symbol while it loads or when it cannot load. Decorative: the surrounding
/// view carries the accessibility label.
struct RemoteImage: View {
    let url: URL?
    /// Size on screen in points; picks the width asked from the bridge.
    var pointWidth: CGFloat = 200
    var contentMode: ContentMode = .fill
    @Environment(\.modelImageLoader) private var loader
    @State private var image: UIImage?
    @State private var failed = false

    private var pixelWidth: Int { ModelImageWidth.snap(points: pointWidth) }

    var body: some View {
        ZStack {
            Palette.cardSurface.color
            if let shown = image ?? url.flatMap({ loader?.cached($0, width: pixelWidth) }) {
                Image(uiImage: shown).resizable().aspectRatio(contentMode: contentMode)
            } else if failed || url == nil {
                Image(systemName: "cube").font(.title).foregroundStyle(.secondary)
            } else {
                ProgressView()
            }
        }
        .task(id: url) {
            guard let url, let loader, loader.cached(url, width: pixelWidth) == nil else { return }
            failed = false
            image = await loader.image(for: url, width: pixelWidth)
            failed = image == nil
        }
        .clipped()
        .accessibilityHidden(true)
    }
}
