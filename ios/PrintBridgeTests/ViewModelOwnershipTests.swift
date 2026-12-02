import Foundation
import Testing

/// A view that creates its own `@Observable` model must keep it in `@State`.
/// Held in a `let`, every parent update (the printer status changes every second) rebuilds the view with a
/// fresh model, while `.task` does not run again: the page stays on "Loading" for good.
@Suite struct ViewModelOwnershipTests {
    private static let appDir = URL(fileURLWithPath: #filePath)
        .deletingLastPathComponent().deletingLastPathComponent().appendingPathComponent("PrintBridge")

    private static func sources() throws -> [(name: String, text: String)] {
        let files = FileManager.default.enumerator(at: appDir, includingPropertiesForKeys: nil)?
            .compactMap { $0 as? URL }.filter { $0.pathExtension == "swift" } ?? []
        return try files.map { ($0.lastPathComponent, try String(contentsOf: $0, encoding: .utf8)) }
    }

    /// Class names marked `@Observable`.
    static func observableTypes(in text: String) -> Set<String> {
        let regex = /@Observable\s+(?:@\w+\s+)*(?:final\s+)?class\s+(\w+)/
        return Set(text.matches(of: regex).map { String($0.output.1) })
    }

    /// Top-level `View` structs in a file, as (name, body text up to the next top-level declaration).
    static func viewBlocks(in text: String) -> [(name: String, body: String)] {
        let lines = text.components(separatedBy: "\n")
        let header = /^(?:(?:private|fileprivate|public|internal)\s+)?struct\s+(\w+)[^{]*:[^{]*\bView\b/
        var blocks: [(String, [String])] = []
        var current: (String, [String])?
        for line in lines {
            let topLevel = !(line.first?.isWhitespace ?? true) && line.first != "}"
            if topLevel {
                if let current { blocks.append(current) }
                current = line.firstMatch(of: header).map { (String($0.output.1), [line]) }
            } else {
                current?.1.append(line)
            }
        }
        if let current { blocks.append(current) }
        return blocks.map { ($0.0, $0.1.joined(separator: "\n")) }
    }

    /// `View.property` names that hold a model in a `let` while the same view also creates that model.
    static func violations(in text: String, observable: Set<String>) -> [String] {
        let stored = /(?m)^\s*(?:private\s+)?let\s+(\w+)\s*:\s*(\w+)\s*$/
        return viewBlocks(in: text).flatMap { view in
            view.body.matches(of: stored).compactMap { match -> String? in
                let type = String(match.output.2)
                guard observable.contains(type) else { return nil }
                let creates = view.body.contains("\(type)(") || view.body.contains("?? \(type)(")
                return creates ? "\(view.name).\(match.output.1)" : nil
            }
        }
    }

    @Test func detectorFlagsLetHeldModelCreatedInInit() {
        let bad = """
        struct Page: View {
            let model: PageModel
            init() { self.model = PageModel() }
            var body: some View { Text("") }
        }
        """
        let good = """
        struct Page: View {
            @State private var model: PageModel
            init() { _model = State(initialValue: PageModel()) }
            var body: some View { Text("") }
        }
        struct Child: View {
            let model: PageModel
            var body: some View { Text("") }
        }
        """
        #expect(Self.violations(in: bad, observable: ["PageModel"]) == ["Page.model"])
        #expect(Self.violations(in: good, observable: ["PageModel"]).isEmpty)
    }

    @Test func viewsKeepModelsTheyCreateInState() throws {
        let files = try Self.sources()
        #expect(files.count > 50, "app sources not found at \(Self.appDir.path)")
        let observable = files.reduce(into: Set<String>()) { $0.formUnion(Self.observableTypes(in: $1.text)) }
        #expect(observable.contains("AMSSettingsModel"))
        let found = files.flatMap { file in Self.violations(in: file.text, observable: observable).map { "\(file.name): \($0)" } }
        #expect(found.isEmpty, "use @State for models a view creates: \(found)")
    }
}
