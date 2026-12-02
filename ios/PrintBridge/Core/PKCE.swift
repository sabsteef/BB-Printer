import CryptoKit
import Foundation
import Security

/// PKCE (RFC 7636, method S256) and the state/nonce values of the SSO login.
nonisolated enum PKCE {
    /// 32 random bytes as 43 base64url characters: fits the bridge's verifier (43-128), state (1-64) and nonce (16-64).
    /// Throws when the system generator fails: there is deliberately no weaker fallback.
    static func randomToken(byteCount: Int = 32,
                            fill: (Int, UnsafeMutableRawPointer) -> OSStatus = { SecRandomCopyBytes(kSecRandomDefault, $0, $1) }
    ) throws(RandomError) -> String {
        var bytes = [UInt8](repeating: 0, count: byteCount)
        guard fill(byteCount, &bytes) == errSecSuccess else { throw .unavailable }
        return base64URL(Data(bytes))
    }

    enum RandomError: LocalizedError, Equatable {
        case unavailable
        var errorDescription: String? { String(localized: "This device cannot generate a secure random value. SSO sign-in was aborted.") }
    }

    static func challenge(for verifier: String) -> String {
        base64URL(Data(SHA256.hash(data: Data(verifier.utf8))))
    }

    static func base64URL(_ data: Data) -> String {
        data.base64EncodedString()
            .replacingOccurrences(of: "+", with: "-")
            .replacingOccurrences(of: "/", with: "_")
            .replacingOccurrences(of: "=", with: "")
    }
}

/// The values of one SSO attempt, kept in memory only.
nonisolated struct SSOAttempt: Sendable, Equatable {
    let verifier: String
    let state: String
    let nonce: String

    static func make(fill: (Int, UnsafeMutableRawPointer) -> OSStatus = { SecRandomCopyBytes(kSecRandomDefault, $0, $1) }
    ) throws(PKCE.RandomError) -> SSOAttempt {
        SSOAttempt(verifier: try PKCE.randomToken(fill: fill), state: try PKCE.randomToken(fill: fill),
                   nonce: try PKCE.randomToken(fill: fill))
    }

    var challenge: String { PKCE.challenge(for: verifier) }

    enum CallbackError: LocalizedError, Equatable {
        case unexpectedURL
        case stateMismatch
        case missingCode
        case duplicateParameter

        var errorDescription: String? {
            switch self {
            case .unexpectedURL, .missingCode, .duplicateParameter: String(localized: "Unexpected response from SSO sign-in. Try again.")
            case .stateMismatch: String(localized: "The SSO sign-in does not belong to this attempt and was aborted.")
            }
        }
    }

    /// Validates `printbridge://sso?code&state` and returns the one-time code.
    func code(fromCallback url: URL) throws(CallbackError) -> String {
        guard url.scheme?.lowercased() == "printbridge", url.host()?.lowercased() == "sso",
              let items = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems
        else { throw .unexpectedURL }
        // A repeated code or state is ambiguous (parameter pollution): refuse instead of picking one.
        for name in ["code", "state"] where items.filter({ $0.name == name }).count > 1 { throw .duplicateParameter }
        let returned = items.first { $0.name == "state" }?.value ?? ""
        guard Self.constantTimeEqual(returned, state) else { throw .stateMismatch }
        guard let code = items.first(where: { $0.name == "code" })?.value, !code.isEmpty else { throw .missingCode }
        return code
    }

    private static func constantTimeEqual(_ a: String, _ b: String) -> Bool {
        let x = Array(a.utf8), y = Array(b.utf8)
        guard x.count == y.count else { return false }
        return zip(x, y).reduce(0) { $0 | ($1.0 ^ $1.1) } == 0
    }
}
