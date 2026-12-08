import Foundation

/// How the app reaches the bridge. All secrets (including the device token) are stored only in the Keychain.
nonisolated struct BridgeConfig: Codable, Sendable, Equatable {
    var baseURL: URL
    /// Cloudflare Access service token; empty when the bridge is reached directly.
    var accessClientID: String
    var accessClientSecret: String
    var token: String
    /// Per-device credential from the control login; nil until the user has logged in on this device.
    var deviceToken: String?

    enum PairingError: LocalizedError, Equatable {
        case unreadable
        case invalidURL
        case insecureURL
        case missingToken
        case incompleteAccessToken

        var errorDescription: String? {
            switch self {
            case .unreadable: String(localized: "This pairing code cannot be read.")
            case .invalidURL: String(localized: "The pairing code does not contain a valid bridge address.")
            case .insecureURL: String(localized: "A bridge on the internet must be reachable over https.")
            case .missingToken: String(localized: "The pairing code is missing a valid bridge token.")
            case .incompleteAccessToken: String(localized: "The pairing code contains only half of the Cloudflare service token.")
            }
        }
    }

    private struct PairingPayload: Decodable {
        let url: String
        let token: String
        let cfID: String?
        let cfSecret: String?

        enum CodingKeys: String, CodingKey {
            case url, token
            case cfID = "cf_id"
            case cfSecret = "cf_secret"
        }
    }

    /// Parses a pairing code: JSON `{"url","token","cf_id","cf_secret"}`, raw or base64-encoded.
    static func fromPairingCode(_ code: String) throws(PairingError) -> BridgeConfig {
        let trimmed = code.trimmingCharacters(in: .whitespacesAndNewlines)
        let json = trimmed.hasPrefix("{") ? Data(trimmed.utf8) : Data(base64Encoded: trimmed)
        guard let json, let payload = try? JSONDecoder().decode(PairingPayload.self, from: json) else {
            throw .unreadable
        }
        guard let url = URL(string: payload.url), let scheme = url.scheme, url.host() != nil else {
            throw .invalidURL
        }
        guard scheme == "https" || (scheme == "http" && isLocal(url)) else { throw .insecureURL }
        guard payload.token.count >= 32 else { throw .missingToken }
        let id = payload.cfID ?? "", secret = payload.cfSecret ?? ""
        guard id.isEmpty == secret.isEmpty else { throw .incompleteAccessToken }
        return BridgeConfig(baseURL: url, accessClientID: id, accessClientSecret: secret, token: payload.token)
    }

    /// The code another device pairs with, in the form `fromPairingCode` reads. Leaves out the device token: a new
    /// device has to sign in by itself before it may control.
    func pairingCode() -> String {
        var payload = ["url": baseURL.absoluteString, "token": token]
        if !accessClientID.isEmpty {
            payload["cf_id"] = accessClientID
            payload["cf_secret"] = accessClientSecret
        }
        let data = (try? JSONEncoder().encode(payload)) ?? Data() // strings only: cannot fail
        return data.base64EncodedString()
    }

    /// Hosts that App Transport Security lets us reach over plain HTTP (NSAllowsLocalNetworking).
    private static func isLocal(_ url: URL) -> Bool {
        guard let host = url.host()?.lowercased() else { return false }
        if host == "localhost" || host.hasSuffix(".local") { return true }
        let octets = host.split(separator: ".").compactMap { Int($0) }
        guard octets.count == 4 else { return false }
        return octets[0] == 10 || octets[0] == 127 || (octets[0] == 192 && octets[1] == 168)
            || (octets[0] == 172 && (16...31).contains(octets[1]))
    }
}
