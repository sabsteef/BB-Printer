import AuthenticationServices
import Foundation
import Observation
import UIKit

/// Pairing config plus the control login of this device. Owns the device token: every change is
/// written to the Keychain, and a rejected token (revoked, unknown) is cleared and asks for a new login.
@Observable
final class BridgeSession {
    private(set) var config: BridgeConfig
    private(set) var loginMethods = ["password"]
    var isPresentingLogin = false
    /// Why the login sheet opened, e.g. "this device was revoked"; nil for a first login.
    private(set) var loginNotice: String?

    /// Set when the token could not be written to or wiped from the Keychain; shown on the login sheet.
    private(set) var storageError: String?

    enum StorageError: LocalizedError, Equatable {
        case cannotStore, cannotClear
        var errorDescription: String? {
            switch self {
            case .cannotStore: String(localized: "The sign-in token could not be stored securely on this device. Try again.")
            case .cannotClear: String(localized: "The sign-in token could not be erased from the Keychain. It may come back at the next launch; sign out again then.")
            }
        }
    }

    static var staysTrustedWarning: String {
        String(localized: "This device may still be trusted on the bridge. Revoke it with: bridge device revoke")
    }

    private let persist: (BridgeConfig) throws -> Void
    private let makeClient: (BridgeConfig) -> BridgeClient

    init(config: BridgeConfig,
         persist: @escaping (BridgeConfig) throws -> Void = KeychainStore.save,
         makeClient: @escaping (BridgeConfig) -> BridgeClient = { BridgeClient(config: $0) }) {
        self.config = config
        self.persist = persist
        self.makeClient = makeClient
    }

    /// Always built from the current config, so it never carries a stale device token.
    var client: BridgeClient { makeClient(config) }
    var isTrusted: Bool { config.deviceToken?.isEmpty == false }
    var supportsSSO: Bool { loginMethods.contains("sso") }
    private var deviceName: String { "BB-Printer (\(UIDevice.current.model))" }

    /// Runs one request with the current client. A "log in again" error is routed through `handle`
    /// (only when the token it was sent with is still the current one) and rethrown for the caller.
    func call<T>(_ work: (BridgeClient) async throws -> T) async throws -> T {
        let usedToken = config.deviceToken
        do {
            return try await work(makeClient(config))
        } catch {
            handle(error, usedToken: usedToken)
            throw error
        }
    }

    /// Asks the bridge which login methods exist and whether the stored token still counts.
    /// Network errors propagate and leave the token alone: offline is not revoked.
    func refresh() async throws {
        let usedToken = config.deviceToken
        let info = try await makeClient(config).info()
        loginMethods = info.loginMethods.isEmpty ? ["password"] : info.loginMethods
        // A newer login may have replaced the token while this answer was in flight.
        if isTrusted, !info.deviceTrusted, config.deviceToken == usedToken {
            requireLogin(notice: BridgeError.deviceRevoked.localizedDescription)
        }
    }

    func requestLogin() {
        loginNotice = nil
        isPresentingLogin = true
    }

    /// Returns true when `error` meant "log in again". `usedToken` is the device token the failed request
    /// carried: when a newer login replaced it meanwhile, the answer is stale and the new token is kept.
    @discardableResult
    func handle(_ error: any Error, usedToken: String?) -> Bool {
        guard let error = error as? BridgeError, error.requiresLogin else { return false }
        if config.deviceToken == usedToken { requireLogin(notice: error.localizedDescription) }
        return true
    }

    func login(username: String, password: String) async throws {
        let credential = try await client.login(username: username, password: password, deviceName: deviceName)
        try adopt(credential)
    }

    /// SSO via the browser sheet. `authenticate` opens the URL and returns the callback URL.
    /// Returns false when the user cancelled the sheet.
    func loginWithSSO(authenticate: (URL) async throws -> URL) async throws -> Bool {
        let attempt = try SSOAttempt.make()
        let start = client.ssoStartURL(challenge: attempt.challenge, state: attempt.state, nonce: attempt.nonce)
        let callback: URL
        do {
            callback = try await authenticate(start)
        } catch let error as ASWebAuthenticationSessionError where error.code == .canceledLogin {
            return false
        }
        let code = try attempt.code(fromCallback: callback)
        let credential = try await client.ssoLogin(code: code, verifier: attempt.verifier,
                                                   nonce: attempt.nonce, deviceName: deviceName)
        try adopt(credential)
        return true
    }

    /// Revokes this device on the bridge, then forgets the token. The token is cleared even when the
    /// bridge is unreachable or refuses; the returned text then says the device may stay trusted there.
    func logout() async -> String? {
        let revoked = await revokeOnBridge()
        clearToken()
        let warning = revoked ? nil : String(localized: "Signed out locally, but revoking on the bridge failed. \(Self.staysTrustedWarning)")
        return [warning, storageError].compactMap { $0 }.joined(separator: " ").nilIfEmpty
    }

    /// Best-effort revoke on the bridge, then `deleteStored` removes the pairing from this device.
    /// Unpairing always goes through locally; the returned text says what the user must still do.
    func unpair(deleteStored: () throws -> Void = KeychainStore.delete) async -> String? {
        var notes: [String] = []
        if isTrusted, !(await revokeOnBridge()) { notes.append(Self.staysTrustedWarning) }
        do { try deleteStored() } catch {
            notes.append(String(localized: "The keys could not be erased from the Keychain."))
        }
        return notes.isEmpty ? nil : String(localized: "App unpaired. \(notes.joined(separator: " "))")
    }

    /// True when the bridge no longer trusts this device (revoked now, or already untrusted).
    private func revokeOnBridge() async -> Bool {
        do {
            try await client.logout()
            return true
        } catch let error as BridgeError where error.requiresLogin {
            return true
        } catch {
            return false
        }
    }

    private func adopt(_ credential: DeviceCredential) throws {
        var updated = config
        updated.deviceToken = credential.deviceToken
        do { try persist(updated) } catch { throw StorageError.cannotStore }
        config = updated
        storageError = nil
        loginNotice = nil
        isPresentingLogin = false
    }

    private func requireLogin(notice: String) {
        clearToken()
        loginNotice = notice
        isPresentingLogin = true
    }

    private func clearToken() {
        var updated = config
        updated.deviceToken = nil
        config = updated
        do {
            try persist(updated)
            storageError = nil
        } catch {
            storageError = StorageError.cannotClear.localizedDescription
        }
    }
}

private extension String {
    var nilIfEmpty: String? { isEmpty ? nil : self }
}
