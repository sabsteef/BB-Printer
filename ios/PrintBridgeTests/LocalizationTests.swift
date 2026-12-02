import SwiftUI
import Testing
import UIKit
@testable import PrintBridge

/// The String Catalogs are the single source of translations: every key needs Dutch, none may be stale.
@Suite struct LocalizationCatalogTests {
    private static let iosDir = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()

    private struct Catalog: Decodable {
        struct Entry: Decodable {
            struct Loc: Decodable {
                struct Unit: Decodable { let value: String }
                struct Plural: Decodable { let plural: [String: Variation] }
                struct Variation: Decodable { let stringUnit: Unit }
                let stringUnit: Unit?
                let variations: Plural?
            }
            let extractionState: String?
            let localizations: [String: Loc]?
        }
        let sourceLanguage: String
        let strings: [String: Entry]
    }

    private func load(_ dir: String) throws -> Catalog {
        let url = Self.iosDir.appendingPathComponent(dir).appendingPathComponent("Localizable.xcstrings")
        return try JSONDecoder().decode(Catalog.self, from: Data(contentsOf: url))
    }

    @Test(arguments: ["PrintBridge", "PrintBridgeWidgets"])
    func everyKeyHasDutchAndNoneIsStale(dir: String) throws {
        let catalog = try load(dir)
        #expect(catalog.sourceLanguage == "en")
        for (key, entry) in catalog.strings {
            #expect(entry.extractionState != "stale", "stale key: \(key)")
            let nl = entry.localizations?["nl"]
            let text = nl?.stringUnit?.value ?? nl?.variations?.plural["other"]?.stringUnit.value
            #expect(text?.isEmpty == false, "no nl translation: \(key)")
        }
    }

    /// A command-line build does not extract new strings into the catalog, so a fixed UI text added in code would
    /// silently stay English. Every literal passed to a localizing API must be a catalog key.
    @Test func everyFixedUITextIsInTheCatalog() throws {
        let keys = Set(try load("PrintBridge").strings.keys)
        let verbatim: Set<String> = ["BB-Printer", "?", "%", "0", "1", "10", "°C", "minus", "plus"]
        let pattern = try Regex(#"(?:String\(localized: |Text\(|Button\(|Label\(|\.navigationTitle\(|ProgressView\(|ContentUnavailableView\(|Toggle\(|Section\(|\.alert\(|\.confirmationDialog\(|\.accessibilityLabel\(|\.accessibilityHint\()"((?:[^"\\]|\\.)*)""#)
        let appDir = Self.iosDir.appendingPathComponent("PrintBridge")
        let files = FileManager.default.enumerator(at: appDir, includingPropertiesForKeys: nil)?
            .compactMap { $0 as? URL }.filter { $0.pathExtension == "swift" } ?? []
        #expect(files.count > 50)
        var missing: [String] = []
        for file in files {
            let text = try String(contentsOf: file, encoding: .utf8)
            for match in text.matches(of: pattern) {
                guard let raw = match.output[1].substring.map(String.init), !raw.isEmpty, !raw.contains("\\(") else { continue }
                let key = raw.replacingOccurrences(of: "\\\"", with: "\"")
                if !keys.contains(key) && !verbatim.contains(key) { missing.append("\(file.lastPathComponent): \(key)") }
            }
        }
        #expect(missing.isEmpty, "not in Localizable.xcstrings: \(missing)")
    }

    @Test func infoPlistStringsHaveDutch() throws {
        let url = Self.iosDir.appendingPathComponent("PrintBridge/InfoPlist.xcstrings")
        let catalog = try JSONDecoder().decode(Catalog.self, from: Data(contentsOf: url))
        #expect(!catalog.strings.isEmpty)
        for (key, entry) in catalog.strings { #expect(entry.localizations?["nl"] != nil, "\(key)") }
    }

    @Test func formatSpecifiersMatchBetweenEnglishKeyAndDutch() throws {
        let spec = try Regex(#"%(\d+\$)?[@dflu]|%lld|%lf"#)
        for (key, entry) in try load("PrintBridge").strings {
            guard let nl = entry.localizations?["nl"]?.stringUnit?.value else { continue }
            #expect(key.matches(of: spec).count == nl.matches(of: spec).count, "specifier mismatch: \(key)")
        }
    }
}

/// A few strings and a view, resolved under en and nl.
@Suite @MainActor struct LocalizationRenderTests {
    private func bundle(_ code: String) throws -> Bundle {
        let path = try #require(Bundle.main.path(forResource: code, ofType: "lproj"), "\(code).lproj missing")
        return try #require(Bundle(path: path))
    }

    @Test func stringsResolvePerLanguage() throws {
        let en = try bundle("en"), nl = try bundle("nl")
        #expect(String(localized: "Calibration is only possible when the printer is idle.", bundle: en)
                == "Calibration is only possible when the printer is idle.")
        #expect(String(localized: "The printer is offline.", bundle: nl) == "De printer is offline.")
        #expect(String(localized: "The printer is busy.", bundle: nl) == "De printer is bezig.")
    }

    @Test func viewRendersDifferentlyPerLocale() throws {
        func image(_ code: String) throws -> Data {
            let view = StatusBanner(role: .warning, message: "Filament change in progress. Temperature, fans and motion are blocked.") { EmptyView() }
                .environment(\.locale, Locale(identifier: code))
                .frame(width: 360)
                .background(Color.white)
            let renderer = ImageRenderer(content: view)
            renderer.scale = 1
            return try #require(renderer.uiImage?.pngData())
        }
        #expect(try image("en") != image("nl"))
    }
}
