import AuthenticationServices
import Foundation
import Testing
@testable import PrintBridge

private let credentialJSON = #"{"device_id":"d1","device_token":"new-token"}"#
private let infoUntrusted = #"{"login_methods":["password"],"device_trusted":false}"#

private struct PersistFailure: Error {}

/// A session wired to a stub bridge; `stored` records every config handed to the persist closure.
@MainActor private final class Harness {
    let server = StubServer()
    var stored: [BridgeConfig] = []
    var failPersist = false
    let session: BridgeSession

    init(deviceToken: String? = "old-token") {
        var config = server.config
        config.deviceToken = deviceToken
        let server = server
        var harnessRef: Harness?
        session = BridgeSession(config: config, persist: { config in
            if harnessRef?.failPersist == true { throw PersistFailure() }
            harnessRef?.stored.append(config)
        }, makeClient: { server.client($0) })
        harnessRef = self
    }

    func waitUntilHeld(_ path: String) async throws {
        for _ in 0..<400 where server.waitingCount(path) == 0 { try await Task.sleep(for: .milliseconds(5)) }
        try #require(server.waitingCount(path) > 0)
    }
}

@Suite @MainActor struct StaleResponseTests {
    @Test func `an old info answer after a new login keeps the new token`() async throws {
        let h = Harness()
        h.server.reply("/api/v1/info", json: infoUntrusted)
        h.server.hold("/api/v1/info")
        h.server.reply("/api/v1/auth/login", json: credentialJSON)

        let refresh = Task { try await h.session.refresh() }
        try await h.waitUntilHeld("/api/v1/info")
        try await h.session.login(username: "u", password: "p") // adopts new-token while info is in flight
        h.server.release("/api/v1/info")
        try await refresh.value

        #expect(h.session.config.deviceToken == "new-token")
        #expect(!h.session.isPresentingLogin && h.session.loginNotice == nil)
    }

    @Test func `an untrusted info answer for the current token still clears it`() async throws {
        let h = Harness()
        h.server.reply("/api/v1/info", json: infoUntrusted)
        try await h.session.refresh()
        #expect(!h.session.isTrusted && h.session.isPresentingLogin)
        #expect(h.stored.last?.deviceToken == nil)
    }

    @Test func `a stale login_required error does not clear a newer token`() {
        let h = Harness()
        #expect(h.session.handle(BridgeError.loginRequired, usedToken: "an-older-token"))
        #expect(h.session.config.deviceToken == "old-token" && !h.session.isPresentingLogin)
    }
}

@Suite @MainActor struct ClientProviderTests {
    @Test func `call builds the client from the current token each time`() async throws {
        let h = Harness()
        h.server.reply("/api/v1/auth/login", json: credentialJSON)
        let before = try await h.session.call { $0.config.deviceToken }
        try await h.session.login(username: "u", password: "p")
        let after = try await h.session.call { $0.config.deviceToken }
        #expect(before == "old-token" && after == "new-token")
        #expect(h.session.client.config.deviceToken == "new-token")
    }

    @Test func `call routes a revocation through the session and rethrows`() async {
        let h = Harness()
        await #expect(throws: BridgeError.deviceRevoked) {
            try await h.session.call { _ in throw BridgeError.deviceRevoked }
        }
        #expect(!h.session.isTrusted && h.session.isPresentingLogin)
    }

    @Test func `call ignores a revocation that belongs to an already replaced token`() async throws {
        let h = Harness()
        h.server.reply("/api/v1/auth/login", json: credentialJSON)
        await #expect(throws: BridgeError.loginRequired) {
            try await h.session.call { _ in
                try await h.session.login(username: "u", password: "p")
                throw BridgeError.loginRequired
            }
        }
        #expect(h.session.config.deviceToken == "new-token" && !h.session.isPresentingLogin)
    }

    @Test func `files and alerts views hold the session, not a client`() {
        let h = Harness()
        #expect(FilesRootView(session: h.session).session === h.session)
        #expect(AlertsRootView(session: h.session, dashboard: DashboardModel(session: h.session)).session === h.session)
    }
}

@Suite @MainActor struct LogoutTests {
    @Test func `logout revokes on the bridge and clears the token`() async {
        let h = Harness()
        h.server.reply("/api/v1/auth/logout", json: "{}")
        #expect(await h.session.logout() == nil)
        #expect(!h.session.isTrusted && h.stored.last?.deviceToken == nil)
        #expect(h.server.requests(to: "/api/v1/auth/logout").first?.value(forHTTPHeaderField: "X-Device-Token") == "old-token")
    }

    @Test func `logout on an unreachable bridge still clears and warns about revoke`() async throws {
        let h = Harness()
        h.server.reply("/api/v1/auth/logout", StubServer.Reply(failure: URLError(.notConnectedToInternet)))
        let warning = try #require(await h.session.logout())
        #expect(warning.contains("bridge device revoke"))
        #expect(!h.session.isTrusted)
    }

    @Test func `logout of an already revoked device is silent`() async {
        let h = Harness()
        h.server.reply("/api/v1/auth/logout", json: #"{"error":"revoked","code":"device_revoked"}"#, status: 403)
        #expect(await h.session.logout() == nil)
        #expect(!h.session.isTrusted)
    }

    @Test func `unpair revokes first, then deletes local config`() async {
        let h = Harness()
        h.server.reply("/api/v1/auth/logout", json: "{}")
        var deleted = false
        #expect(await h.session.unpair(deleteStored: { deleted = true }) == nil)
        #expect(deleted && h.server.requests(to: "/api/v1/auth/logout").count == 1)
    }

    @Test func `unpair still deletes locally when the revoke fails and says so`() async throws {
        let h = Harness()
        h.server.reply("/api/v1/auth/logout", StubServer.Reply(failure: URLError(.timedOut)))
        var deleted = false
        let note = try #require(await h.session.unpair(deleteStored: { deleted = true }))
        #expect(deleted && note.contains("bridge device revoke"))
    }

    @Test func `unpair without a device token skips the bridge call`() async {
        let h = Harness(deviceToken: nil)
        #expect(await h.session.unpair(deleteStored: {}) == nil)
        #expect(h.server.requests(to: "/api/v1/auth/logout").isEmpty)
    }

    @Test func `unpair reports a Keychain that cannot be wiped`() async throws {
        let h = Harness(deviceToken: nil)
        let note = try #require(await h.session.unpair(deleteStored: { throw PersistFailure() }))
        #expect(note.contains("Keychain"))
    }
}

@Suite @MainActor struct SSOFlowTests {
    @Test func `a callback with another state is refused and nothing is stored`() async {
        let h = Harness(deviceToken: nil)
        await #expect(throws: SSOAttempt.CallbackError.stateMismatch) {
            _ = try await h.session.loginWithSSO { _ in URL(string: "printbridge://sso?code=abc&state=forged")! }
        }
        #expect(!h.session.isTrusted && h.stored.isEmpty)
        #expect(h.server.requests(to: "/api/v1/auth/sso").isEmpty)
    }

    @Test func `a cancelled sheet returns false without side effects`() async throws {
        let h = Harness(deviceToken: nil)
        let done = try await h.session.loginWithSSO { _ in throw ASWebAuthenticationSessionError(.canceledLogin) }
        #expect(!done && !h.session.isTrusted && h.stored.isEmpty)
    }

    @Test func `duplicate callback parameters abort the login`() async {
        let h = Harness(deviceToken: nil)
        await #expect(throws: SSOAttempt.CallbackError.duplicateParameter) {
            _ = try await h.session.loginWithSSO { start in
                let state = URLComponents(url: start, resolvingAgainstBaseURL: false)?.queryItems?.first { $0.name == "state" }?.value ?? ""
                return URL(string: "printbridge://sso?code=a&code=b&state=\(state)")!
            }
        }
        #expect(!h.session.isTrusted)
    }

    @Test func `a matching callback exchanges the code and adopts the token`() async throws {
        let h = Harness(deviceToken: nil)
        h.server.reply("/api/v1/auth/sso", json: credentialJSON)
        let done = try await h.session.loginWithSSO { start in
            let state = URLComponents(url: start, resolvingAgainstBaseURL: false)?.queryItems?.first { $0.name == "state" }?.value ?? ""
            return URL(string: "printbridge://sso?code=one-time&state=\(state)")!
        }
        #expect(done && h.session.config.deviceToken == "new-token")
    }
}

@Suite @MainActor struct StorageFailureTests {
    @Test func `a token that cannot be stored fails the login and is not adopted`() async {
        let h = Harness(deviceToken: nil)
        h.server.reply("/api/v1/auth/login", json: credentialJSON)
        h.failPersist = true
        await #expect(throws: BridgeSession.StorageError.cannotStore) {
            try await h.session.login(username: "u", password: "p")
        }
        #expect(!h.session.isTrusted)
        #expect(BridgeSession.StorageError.cannotStore.errorDescription?.contains("stored") == true)
    }

    @Test func `a token that cannot be wiped is cleared in memory and surfaced`() async throws {
        let h = Harness()
        h.failPersist = true
        #expect(h.session.handle(BridgeError.deviceRevoked, usedToken: "old-token"))
        #expect(!h.session.isTrusted && h.session.isPresentingLogin)
        #expect(h.session.storageError == BridgeSession.StorageError.cannotClear.errorDescription)
    }

    @Test func `logout reports a failed wipe`() async throws {
        let h = Harness()
        h.server.reply("/api/v1/auth/logout", json: "{}")
        h.failPersist = true
        let note = try #require(await h.session.logout())
        #expect(note.contains("Keychain"))
    }
}

@Suite struct LockedMappingTests {
    @Test func `check maps a 429 locked with Retry-After seconds`() throws {
        let response = HTTPURLResponse(url: URL(string: "https://h.example.com")!, statusCode: 429, httpVersion: nil,
                                       headerFields: ["Retry-After": "600"])!
        let body = Data(#"{"error":"too many failed attempts","code":"locked"}"#.utf8)
        #expect(throws: BridgeError.locked(retryAfter: 600)) { try BridgeClient.check(response, body: body) }
    }

    @Test @MainActor func `a locked login surfaces the wait time`() async throws {
        let h = Harness(deviceToken: nil)
        h.server.reply("/api/v1/auth/login", StubServer.Reply(status: 429, headers: ["Retry-After": "900"],
                                                              body: #"{"error":"x","code":"locked"}"#))
        let error = await #expect(throws: BridgeError.self) { try await h.session.login(username: "u", password: "p") }
        #expect(error == .locked(retryAfter: 900))
        #expect(error?.errorDescription?.contains("15 minutes") == true)
    }

    @Test func `a non-numeric Retry-After is ignored`() {
        let response = HTTPURLResponse(url: URL(string: "https://h.example.com")!, statusCode: 429, httpVersion: nil,
                                       headerFields: ["Retry-After": "Wed, 21 Oct 2026 07:28:00 GMT"])!
        let body = Data(#"{"error":"x","code":"locked"}"#.utf8)
        #expect(throws: BridgeError.locked(retryAfter: nil)) { try BridgeClient.check(response, body: body) }
    }
}
