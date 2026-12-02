import Foundation
import Testing
@testable import PrintBridge

@Suite struct AppShellTests {
    @Test(arguments: [
        ("printbridge://models", AppTab.models),
        ("printbridge://devices", .devices),
        ("printbridge://me", .me),
        ("printbridge://printer", .devices),
        ("printbridge://files", .devices),
        ("printbridge://alerts", .devices),
        ("PrintBridge://devices/job", .devices),
    ])
    func `deep links select a tab`(link: String, tab: AppTab) throws {
        #expect(AppTab(deepLink: try #require(URL(string: link))) == tab)
    }

    @Test(arguments: [("printbridge://files", DeviceRoute.files), ("printbridge://alerts", .alerts)])
    func `files and alerts links push a screen on devices`(link: String, route: DeviceRoute) throws {
        #expect(DeviceRoute(deepLink: try #require(URL(string: link))) == route)
    }

    @Test(arguments: ["printbridge://devices", "printbridge://settings", "https://files"])
    func `other links push nothing`(link: String) throws {
        #expect(DeviceRoute(deepLink: try #require(URL(string: link))) == nil)
    }

    @Test func `the app has three tabs in order`() {
        #expect(AppTab.allCases == [.models, .devices, .me])
    }

    @Test(arguments: ["https://printer", "printbridge://unknown", "printbridge:printer", "mailto:x@example.com"])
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
