import SwiftUI
import Testing
import UIKit
@testable import PrintBridge

/// Renders the Models screens with sample data to PNG files, for a visual check. The folder can be moved with
/// the MODELS_RENDER_DIR environment variable.
/// PNG export for design review; heavy, so only with RENDER_PNGS=1 (TEST_RUNNER_RENDER_PNGS=1 for xcodebuild).
@Suite(.enabled(if: ProcessInfo.processInfo.environment["RENDER_PNGS"] != nil)) @MainActor struct ModelsRenderTests {
    private static let outDir = URL(fileURLWithPath: ProcessInfo.processInfo.environment["MODELS_RENDER_DIR"]
        ?? NSTemporaryDirectory() + "laneC-render")

    /// A drawn stand-in for a model picture: tinted gradient with a simple solid.
    private static func art(_ seed: Int) -> UIImage {
        let hues: [CGFloat] = [0.58, 0.08, 0.33, 0.75, 0.95, 0.5]
        let hue = hues[seed % hues.count]
        let size = CGSize(width: 320, height: 320)
        return UIGraphicsImageRenderer(size: size).image { ctx in
            let colors = [UIColor(hue: hue, saturation: 0.35, brightness: 0.95, alpha: 1).cgColor,
                          UIColor(hue: hue, saturation: 0.6, brightness: 0.7, alpha: 1).cgColor]
            let g = CGGradient(colorsSpace: CGColorSpaceCreateDeviceRGB(), colors: colors as CFArray, locations: [0, 1])!
            ctx.cgContext.drawLinearGradient(g, start: .zero, end: CGPoint(x: size.width, y: size.height), options: [])
            UIColor.white.withAlphaComponent(0.85).setFill()
            switch seed % 3 {
            case 0: ctx.cgContext.fillEllipse(in: CGRect(x: 90, y: 90, width: 140, height: 140))
            case 1: ctx.fill(CGRect(x: 90, y: 100, width: 140, height: 120))
            default:
                let p = UIBezierPath()
                p.move(to: CGPoint(x: 160, y: 80)); p.addLine(to: CGPoint(x: 240, y: 230)); p.addLine(to: CGPoint(x: 80, y: 230)); p.close()
                p.fill()
            }
        }
    }

    private static func url(_ n: Int) -> URL { URL(string: "https://public-cdn.bblmw.com/sample/\(n).png")! }

    private static func loader() -> ModelImageLoader {
        let loader = ModelImageLoader { _, _ in Data() }
        for n in 0..<12 { loader.store(art(n), for: url(n)) }
        return loader
    }

    private static let titles = ["Gridfinity bak 2x1", "Cable clip set", "Plantenpot met drainage", "Articulated dragon",
                                 "Headphone stand", "Kaarthouder", "Desk organiser", "Filament spool adapter"]

    fileprivate static func cards(_ offset: Int, count: Int) -> [ModelCard] {
        (0..<count).map { i in
            let n = offset + i
            return ModelCard(id: Int64(1000 + n), title: titles[n % titles.count], coverURL: url(n % 12), author: ["Ann", "Bram", "Chen", "Dina"][n % 4],
                             likes: 120 + n * 431, downloads: 900 + n * 2_700, prints: 40 * n, h2dCompatible: n % 3 == 0)
        }
    }

    private static let detail = ModelDetail(
        id: 1000, title: "Gridfinity bak 2x1 met verdeler", author: ModelAuthor(name: "Ann"),
        images: [url(0), url(1), url(2)],
        description: "Modulaire bak voor het Gridfinity-systeem. Past op elke standaard 42 mm baseplate.\n\nPrint met 3 wanden voor extra sterkte. Geen supports nodig.",
        likes: 1_820, downloads: 12_400, prints: 3_100, favorited: true,
        profiles: [
            ModelProfile(instanceID: 1, profileID: 11, title: "0.4 nozzle, standaard", plates: 1, printSeconds: 7_500, weightGrams: 31.5,
                         filaments: [ModelFilament(type: "PLA", color: "2E86DE", name: "Blauw", grams: 31.5)],
                         compatibility: [ModelCompat(printer: "Bambu Lab H2D", nozzleDiameter: 0.4)], h2dCompatible: true),
            ModelProfile(instanceID: 2, profileID: 12, title: "0.8 nozzle, snel", plates: 2, printSeconds: 2_700, weightGrams: 44,
                         needsAMS: true, filaments: [ModelFilament(type: "PETG", color: "F5A623", name: nil, grams: 30), ModelFilament(type: "PLA", color: "FFFFFF", name: nil, grams: 14)],
                         compatibility: [ModelCompat(printer: "Bambu Lab H2D", nozzleDiameter: 0.8)], nozzleMismatch: true),
            ModelProfile(instanceID: 3, profileID: 13, title: "P1S versie", plates: 1, printSeconds: 9_000, weightGrams: 28,
                         compatibility: [ModelCompat(printer: "Bambu Lab P1S", nozzleDiameter: 0.4)]),
        ], h2dCompatible: true)

    private func render<V: View>(_ view: V, name: String, scheme: ColorScheme) throws -> URL {
        let framed = view
            .frame(width: 393)
            .background(scheme == .dark ? Color.black : Color.white)
            .environment(\.colorScheme, scheme)
            .environment(\.modelImageLoader, Self.loader())
        let renderer = ImageRenderer(content: framed)
        renderer.scale = 2
        let image = try #require(renderer.uiImage)
        try FileManager.default.createDirectory(at: Self.outDir, withIntermediateDirectories: true)
        let file = Self.outDir.appending(path: "\(name)-\(scheme == .dark ? "dark" : "light").png")
        try #require(image.pngData()).write(to: file)
        return file
    }

    /// The Models tab: top bar, tab strip and masonry feed.
    private struct HomeSample: View {
        var panel = false
        var body: some View {
            ZStack(alignment: .leading) {
                VStack(spacing: 0) {
                    ModelsTopBar(query: .constant(""), openMenu: {})
                    ModelsTabStrip(selection: .constant(.forYou))
                    ModelsFeedContent(list: CardList(items: ModelsRenderTests.cards(0, count: 8), phase: .loaded, nextOffset: 8), open: { _ in })
                        .padding(.horizontal, 6)
                }
                .background(Color(.systemGroupedBackground))
                if panel {
                    Color.black.opacity(0.35)
                    ModelsSidePanel(openHistory: {}, openCollections: {}, openAccount: {}, close: {})
                }
            }
        }
    }

    @Test(arguments: [ColorScheme.light, .dark])
    func `home renders`(scheme: ColorScheme) throws {
        let file = try render(HomeSample().frame(height: 900, alignment: .top).clipped(), name: "models-home", scheme: scheme)
        #expect(FileManager.default.fileExists(atPath: file.path))
    }

    @Test(arguments: [ColorScheme.light, .dark])
    func `side panel renders`(scheme: ColorScheme) throws {
        let file = try render(HomeSample(panel: true).frame(height: 900, alignment: .top).clipped(), name: "models-panel", scheme: scheme)
        #expect(FileManager.default.fileExists(atPath: file.path))
    }

    @Test(arguments: [ColorScheme.light, .dark])
    func `history renders`(scheme: ColorScheme) throws {
        let entries = Self.cards(2, count: 6).map { BrowsingEntry(card: $0, viewedAt: Date()) }
        let view = ModelsHistoryContent(entries: entries, open: { _ in }).padding(.horizontal, 6)
            .background(Color(.systemGroupedBackground))
        let file = try render(view, name: "models-history", scheme: scheme)
        #expect(FileManager.default.fileExists(atPath: file.path))
    }

    @Test(arguments: [ColorScheme.light, .dark])
    func `detail renders`(scheme: ColorScheme) throws {
        let view = ModelDetailContent(detail: Self.detail, selectedInstance: 1, onSelect: { _ in }, staticImages: true)
            .background(Color(.systemGroupedBackground))
        let file = try render(view, name: "model-detail", scheme: scheme)
        #expect(FileManager.default.fileExists(atPath: file.path))
    }
}
