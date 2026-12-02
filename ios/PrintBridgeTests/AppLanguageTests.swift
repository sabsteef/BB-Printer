import Testing
@testable import PrintBridge

struct AppLanguageTests {
    @Test func dutchPhoneMapsToNl() {
        #expect(AppLanguage.code(for: ["nl-NL", "en-US"]) == "nl")
        #expect(AppLanguage.code(for: ["nl"]) == "nl")
    }

    @Test func everythingElseMapsToEn() {
        #expect(AppLanguage.code(for: ["en-GB"]) == "en")
        #expect(AppLanguage.code(for: ["de-DE", "nl-NL"]) == "en")
        #expect(AppLanguage.code(for: []) == "en")
    }
}
