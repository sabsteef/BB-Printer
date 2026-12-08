import Foundation
import Testing
@testable import BBPrinter

@Suite struct AppShellTests {
    @Test(arguments: [
        ("bbprinter://models", AppTab.models),
        ("bbprinter://devices", .devices),
        ("bbprinter://me", .me),
        ("bbprinter://printer", .devices),
        ("bbprinter://files", .devices),
        ("bbprinter://alerts", .devices),
        ("BBPrinter://devices/job", .devices),
    ])
    func `deep links select a tab`(link: String, tab: AppTab) throws {
        #expect(AppTab(deepLink: try #require(URL(string: link))) == tab)
    }

    @Test(arguments: [("bbprinter://files", DeviceRoute.files), ("bbprinter://alerts", .alerts)])
    func `files and alerts links push a screen on devices`(link: String, route: DeviceRoute) throws {
        #expect(DeviceRoute(deepLink: try #require(URL(string: link))) == route)
    }

    @Test(arguments: ["bbprinter://devices", "bbprinter://settings", "https://files"])
    func `other links push nothing`(link: String) throws {
        #expect(DeviceRoute(deepLink: try #require(URL(string: link))) == nil)
    }

    @Test func `the app has three tabs in order`() {
        #expect(AppTab.allCases == [.models, .devices, .me])
    }

    @Test(arguments: ["https://printer", "bbprinter://unknown", "bbprinter:printer", "mailto:x@example.com"])
    func `other links are ignored`(link: String) throws {
        #expect(AppTab(deepLink: try #require(URL(string: link))) == nil)
    }

    @Test(arguments: [
        ("https://h2d.example.com/a", "https://h2d.example.com/b", true),
        ("https://h2d.example.com/a", "https://H2D.example.com/b", true),
        ("http://192.168.1.5:8080/a", "http://192.168.1.5:8080/b", true),
        ("https://h2d.example.com/a", "https://evil.example.net/a", false),
        ("https://h2d.example.com/a", "http://h2d.example.com/a", false),
        ("https://h2d.example.com/a", "https://h2d.example.com:8443/a", false),
        ("https://h2d.example.com/a", "https://sub.h2d.example.com/a", false),
    ])
    func `redirects stay on the same origin`(from: String, to: String, allowed: Bool) {
        #expect(SameOriginRedirects.allows(from: URL(string: from), to: URL(string: to)) == allowed)
    }

    @Test func `redirects without a known origin are refused`() {
        #expect(!SameOriginRedirects.allows(from: nil, to: URL(string: "https://h2d.example.com")))
        #expect(!SameOriginRedirects.allows(from: URL(string: "https://h2d.example.com"), to: nil))
    }
}
