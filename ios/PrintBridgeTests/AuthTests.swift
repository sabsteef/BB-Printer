import Foundation
import Security
import Testing
@testable import PrintBridge

private nonisolated let bridgeToken = String(repeating: "b", count: 64)

private nonisolated func client(deviceToken: String?) -> BridgeClient {
    BridgeClient(config: BridgeConfig(baseURL: URL(string: "https://h2d.example.com")!, accessClientID: "cid",
                                      accessClientSecret: "csec", token: bridgeToken, deviceToken: deviceToken))
}

@Suite struct PKCETests {
    @Test func `S256 challenge matches the RFC 7636 vector`() {
        #expect(PKCE.challenge(for: "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk")
                == "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM")
    }

    @Test func `random tokens are base64url, 43 characters and unique`() throws {
        let a = try PKCE.randomToken(), b = try PKCE.randomToken()
        #expect(a.count == 43 && a != b)
        #expect(a.allSatisfy { $0.isLetter || $0.isNumber || $0 == "-" || $0 == "_" })
    }

    @Test func `a failing system generator fails instead of falling back`() {
        #expect(throws: PKCE.RandomError.unavailable) { try PKCE.randomToken(fill: { _, _ in errSecAllocate }) }
        #expect(throws: PKCE.RandomError.unavailable) { try SSOAttempt.make(fill: { _, _ in errSecAllocate }) }
    }

    @Test func `attempt values fit the bridge patterns`() throws {
        let attempt = try SSOAttempt.make()
        #expect(attempt.challenge.count == 43)
        #expect((43...128).contains(attempt.verifier.count))
        #expect((16...64).contains(attempt.nonce.count) && (1...64).contains(attempt.state.count))
    }
}

@Suite struct SSOCallbackTests {
    private let attempt = SSOAttempt(verifier: "v", state: "state-123", nonce: "n")

    @Test func `accepts a matching callback`() throws {
        let url = URL(string: "printbridge://sso?code=abc_DEF&state=state-123")!
        #expect(try attempt.code(fromCallback: url) == "abc_DEF")
    }

    @Test(arguments: [
        ("printbridge://sso?code=abc&state=other", SSOAttempt.CallbackError.stateMismatch),
        ("printbridge://sso?code=abc", .stateMismatch),
        ("printbridge://sso?state=state-123", .missingCode),
        ("printbridge://sso?code=&state=state-123", .missingCode),
        ("printbridge://alerts?code=abc&state=state-123", .unexpectedURL),
        ("https://sso?code=abc&state=state-123", .unexpectedURL),
        ("printbridge://sso?code=abc&code=evil&state=state-123", .duplicateParameter),
        ("printbridge://sso?code=abc&state=state-123&state=state-123", .duplicateParameter),
        ("printbridge://sso?state=other&code=abc&state=state-123", .duplicateParameter),
    ])
    func `rejects a bad callback`(url: String, expected: SSOAttempt.CallbackError) {
        #expect(throws: expected) { try attempt.code(fromCallback: URL(string: url)!) }
    }

    @Test func `start URL carries challenge, state and nonce`() throws {
        let url = client(deviceToken: nil).ssoStartURL(challenge: "c", state: "s", nonce: "n")
        let parts = try #require(URLComponents(url: url, resolvingAgainstBaseURL: false))
        #expect(parts.path == "/sso/start")
        #expect(parts.queryItems?.map(\.name) == ["challenge", "state", "nonce"])
    }
}

@Suite struct DeviceTokenHeaderTests {
    @Test func `non-GET requests carry the device token`() {
        for method in ["POST", "PUT", "DELETE", "PATCH"] {
            let request = client(deviceToken: "dev-token").makeRequest("api/v1/commands", method: method)
            #expect(request.value(forHTTPHeaderField: "X-Device-Token") == "dev-token")
            #expect(request.value(forHTTPHeaderField: "Authorization") == "Bearer \(bridgeToken)")
            #expect(request.value(forHTTPHeaderField: "CF-Access-Client-Id") == "cid")
        }
    }

    @Test func `GET requests and stream headers never carry it`() {
        let c = client(deviceToken: "dev-token")
        #expect(c.makeRequest("api/v1/state").value(forHTTPHeaderField: "X-Device-Token") == nil)
        #expect(c.authHeaders["X-Device-Token"] == nil)
    }

    @Test func `info sends it on its GET so the bridge can report trust`() {
        let request = client(deviceToken: "dev-token").makeRequest("api/v1/info", sendDeviceToken: true)
        #expect(request.value(forHTTPHeaderField: "X-Device-Token") == "dev-token")
    }

    @Test func `no header without a stored token`() {
        #expect(client(deviceToken: nil).makeRequest("x", method: "POST").value(forHTTPHeaderField: "X-Device-Token") == nil)
        #expect(client(deviceToken: "").makeRequest("x", method: "POST").value(forHTTPHeaderField: "X-Device-Token") == nil)
    }

    @Test func `config without a device token still decodes`() throws {
        let old = #"{"baseURL":"https://h.example.com","accessClientID":"","accessClientSecret":"","token":"t"}"#
        #expect(try JSONDecoder().decode(BridgeConfig.self, from: Data(old.utf8)).deviceToken == nil)
    }
}

@Suite struct InfoDecodingTests {
    @Test func `decodes login methods and trust`() throws {
        let info = try JSONDecoder().decode(BridgeInfo.self, from: Data(#"{"login_methods":["password","sso"],"device_trusted":true}"#.utf8))
        #expect(info.supportsSSO && info.deviceTrusted)
    }

    @Test func `null login methods mean password-less list, not a failure`() throws {
        let info = try JSONDecoder().decode(BridgeInfo.self, from: Data(#"{"login_methods":null,"device_trusted":false}"#.utf8))
        #expect(info.loginMethods.isEmpty && !info.supportsSSO)
    }
}

@Suite struct SessionTests {
    private func session() -> BridgeSession {
        BridgeSession(config: client(deviceToken: "dev-token").config, persist: { _ in })
    }

    @Test func `a device_revoked or login_required error clears the token and opens login`() {
        for error in [BridgeError.deviceRevoked, .loginRequired] {
            let s = session()
            #expect(s.isTrusted)
            #expect(s.handle(error, usedToken: "dev-token"))
            #expect(!s.isTrusted && s.isPresentingLogin && s.loginNotice != nil)
        }
    }

    @Test func `other errors leave the login alone`() {
        let s = session()
        #expect(!s.handle(BridgeError.tooManyRequests, usedToken: "dev-token"))
        #expect(!s.handle(URLError(.notConnectedToInternet), usedToken: "dev-token"))
        #expect(s.isTrusted && !s.isPresentingLogin)
    }
}
