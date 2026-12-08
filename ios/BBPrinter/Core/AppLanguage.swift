import Foundation

/// The two languages the app and the bridge texts (HMS, ntfy) support. The user picks one in the app; English is
/// the default, whatever language the phone uses.
nonisolated enum AppLanguage {
    static let storageKey = "appLanguage"
    static let supported = ["en", "nl"]

    /// "nl" when the user chose Dutch, otherwise "en".
    static var code: String { code(stored: UserDefaults.standard.string(forKey: storageKey)) }

    static func code(stored: String?) -> String { stored == "nl" ? "nl" : "en" }

    /// Makes the app's own texts follow the choice. iOS reads it at launch, so a change shows after a restart.
    static func apply(_ defaults: UserDefaults = .standard) {
        defaults.set([code(stored: defaults.string(forKey: storageKey))], forKey: "AppleLanguages")
    }

    static func choose(_ code: String, defaults: UserDefaults = .standard) {
        defaults.set(Self.code(stored: code), forKey: storageKey)
        apply(defaults)
    }

    /// The language the texts on screen are in now, which differs from `code` until the app restarts.
    static var shown: String { Bundle.main.preferredLocalizations.first?.hasPrefix("nl") == true ? "nl" : "en" }
}
