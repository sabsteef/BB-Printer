import Foundation

/// The two languages the app and the bridge texts (HMS, ntfy) support.
nonisolated enum AppLanguage {
    /// "nl" when the phone's first preferred language is Dutch, otherwise "en".
    static var code: String { code(for: Locale.preferredLanguages) }

    static func code(for preferred: [String]) -> String {
        preferred.first?.lowercased().hasPrefix("nl") == true ? "nl" : "en"
    }
}
