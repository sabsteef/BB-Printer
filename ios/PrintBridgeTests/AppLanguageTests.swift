import Foundation
import Testing
@testable import PrintBridge

struct AppLanguageTests {
    @Test func englishIsTheDefault() {
        #expect(AppLanguage.code(stored: nil) == "en")
        #expect(AppLanguage.code(stored: "de") == "en")
        #expect(AppLanguage.code(stored: "nl") == "nl")
    }

    /// Reads the suite's own store: the test runner passes AppleLanguages as a launch argument, which wins on lookup.
    @Test func choosingSetsTheLanguageOfTheAppTexts() throws {
        let suite = "AppLanguageTests-\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        func stored() -> (String?, [String]?) {
            let domain = defaults.persistentDomain(forName: suite) ?? [:]
            return (domain[AppLanguage.storageKey] as? String, domain["AppleLanguages"] as? [String])
        }
        AppLanguage.apply(defaults)
        #expect(stored().1 == ["en"])
        AppLanguage.choose("nl", defaults: defaults)
        #expect(stored().0 == "nl" && stored().1 == ["nl"])
        AppLanguage.choose("fr", defaults: defaults)
        #expect(stored().0 == "en" && stored().1 == ["en"])
    }
}
