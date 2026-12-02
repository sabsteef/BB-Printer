import SwiftUI
import Testing
import UIKit
@testable import PrintBridge

/// Renders the print sheet with sample data to PNG files, for a visual check. The folder can be moved with the
/// PRINT_RENDER_DIR environment variable.
/// PNG export for design review; heavy, so only with RENDER_PNGS=1 (TEST_RUNNER_RENDER_PNGS=1 for xcodebuild).
@Suite(.enabled(if: ProcessInfo.processInfo.environment["RENDER_PNGS"] != nil)) @MainActor struct PrintRenderTests {
    private static let outDir = URL(fileURLWithPath: ProcessInfo.processInfo.environment["PRINT_RENDER_DIR"]
        ?? NSTemporaryDirectory() + "print-render")

    private static let state: JSONValue = {
        let json = """
        {"print":{"gcode_state":"IDLE","print_error":0,"hms":[],
          "ams":{"ams":[
            {"id":"0","info":"3","tray":[
              {"id":"0","tray_type":"PLA","tray_color":"E53935FF","state":11},
              {"id":"1","tray_type":"PETG","tray_color":"1E88E5FF","state":11},
              {"id":"2","state":10}]},
            {"id":"1","info":"103","tray":[
              {"id":"0","tray_type":"PLA","tray_color":"43A047FF","state":11},
              {"id":"1","tray_type":"ABS","tray_color":"212121FF","state":11}]}]},
          "vir_slot":[{"id":"255","tray_type":"TPU","tray_color":"FFFFFFFF","state":11},{"id":"254","state":10}]}}
        """
        return try! JSONDecoder().decode(JSONValue.self, from: Data(json.utf8))
    }()

    private static let meta = FileMeta(name: "benchy.3mf", plates: [
        PlateMeta(index: 1, predictionSeconds: 5_400, weightGrams: 34.7, filaments: [
            FilamentMeta(id: 1, type: "PLA", color: "#E53935FF", usedGrams: 21.4, usedMeters: 7.1, extruder: 0),
            FilamentMeta(id: 2, type: "PLA", color: "#FDD835FF", usedGrams: 9.8, usedMeters: 3.2, extruder: 0),
            FilamentMeta(id: 3, type: "ABS", color: "#212121FF", usedGrams: 3.5, usedMeters: 1.2, extruder: 1),
        ]),
    ])

    private func render(dark: Bool) async throws -> URL {
        let api = FakePrintAPI()
        api.snapshot = Snapshot(connected: true, state: Self.state)
        api.previews = [PrintPreview(plate: 1, mapping: [
            PrintMapEntry(filamentID: 1, amsID: 0, slotID: 0),
            PrintMapEntry(filamentID: 3, amsID: 1, slotID: 1),
        ], warnings: [PrintWarning(code: "no_match", filamentID: 2)], confirmToken: "t",
            bedType: .cool)]
        let model = PrintSheetModel(file: PrintFixtures.file, directory: .root, meta: Self.meta, initialPlate: 1,
                                    gateway: FakePrintGateway(api: api))
        await model.load()
        let size = CGSize(width: 430, height: 1500)
        let scene = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first
        let window = scene.map { UIWindow(windowScene: $0) } ?? UIWindow()
        window.frame = CGRect(origin: .zero, size: size)
        window.overrideUserInterfaceStyle = dark ? .dark : .light
        window.rootViewController = UIHostingController(rootView: PrintSheet(model: model))
        window.isHidden = false
        window.layoutIfNeeded()
        try await Task.sleep(for: .milliseconds(800)) // the sheet's own load() has run and reset the rows
        // Filament 2 (yellow PLA) goes on the blue PETG spool: material and colour warnings; plate differs from the file.
        model.setTray(TrayKey(amsID: 0, slotID: 1), forFilament: 2)
        model.setBedType(.textured)
        try await Task.sleep(for: .milliseconds(500))
        let image = UIGraphicsImageRenderer(size: size).image { _ in
            window.drawHierarchy(in: CGRect(origin: .zero, size: size), afterScreenUpdates: true)
        }
        try FileManager.default.createDirectory(at: Self.outDir, withIntermediateDirectories: true)
        let file = Self.outDir.appendingPathComponent("print-sheet-\(dark ? "dark" : "light").png")
        try #require(image.pngData()).write(to: file)
        window.isHidden = true
        return file
    }

    @Test func `renders light and dark PNGs`() async throws {
        for dark in [false, true] {
            let file = try await render(dark: dark)
            #expect(FileManager.default.fileExists(atPath: file.path))
        }
    }
}
