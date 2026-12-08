import Foundation

nonisolated enum BridgeError: LocalizedError, Equatable {
    /// Cloudflare Access refused the request (wrong or expired service token).
    case accessDenied
    /// The bridge rejected the bridge token.
    case unauthorized
    /// A control request needs a trusted device: no, an unknown or an unreadable device token.
    case loginRequired
    /// The bridge no longer trusts this device (revoked on the bridge).
    case deviceRevoked
    case invalidCredentials
    /// Too many failed logins; `retryAfter` is the bridge's `Retry-After` in seconds.
    case locked(retryAfter: Int?)
    case ssoUnavailable
    case ssoDenied
    case notConfigured
    case tooManyRequests
    case invalidResponse
    /// The printer's current state does not allow the request; `code` is the bridge's reason.
    case preconditionFailed(code: String, message: String)
    case conflict
    /// A multi-step action reached the printer only in part.
    case partialResult
    case tooLarge
    case notFound
    case server(status: Int, message: String)

    var errorDescription: String? {
        switch self {
        case .accessDenied: String(localized: "Cloudflare denies access. Check the service token.")
        case .unauthorized: String(localized: "The bridge does not accept the token. Pair the app again.")
        case .loginRequired: String(localized: "Sign in to control the printer.")
        case .deviceRevoked: String(localized: "This device was revoked on the bridge. Sign in again.")
        case .invalidCredentials: String(localized: "Incorrect username or password.")
        case .locked(let retryAfter): Self.lockedMessage(retryAfter: retryAfter)
        case .ssoUnavailable: String(localized: "SSO sign-in is not available on the bridge right now.")
        case .ssoDenied: String(localized: "SSO sign-in was denied for this account.")
        case .notConfigured: String(localized: "No printer has been set up on the bridge yet.")
        case .tooManyRequests: String(localized: "Slow down: too many commands in a row.")
        case .invalidResponse: String(localized: "Unexpected response from the bridge.")
        case .preconditionFailed(let code, _): String(localized: "The printer does not allow this right now (\(code)).")
        case .conflict: String(localized: "This already exists on the printer.")
        case .partialResult: String(localized: "Part of the command was carried out. Check the printer.")
        case .tooLarge: String(localized: "The file is too large for the bridge.")
        case .notFound: String(localized: "Not found on the printer or the bridge.")
        case .server(let status, let message): String(localized: "Bridge error \(status): \(message)")
        }
    }

    /// The stored device token is no longer good: clear it and ask for a new login.
    var requiresLogin: Bool {
        switch self {
        case .loginRequired, .deviceRevoked: true
        default: false
        }
    }

    static func lockedMessage(retryAfter: Int?) -> String {
        guard let seconds = retryAfter, seconds > 0 else {
            return String(localized: "Too many failed attempts. Try again later.")
        }
        let minutes = (seconds + 59) / 60
        if minutes <= 1 { return String(localized: "Too many failed attempts. Try again in a minute.") }
        return String(localized: "Too many failed attempts. Try again in \(minutes) minutes.")
    }

    private struct ErrorBody: Decodable {
        let error: String
        let code: String?
        let reason: String?
    }

    /// Maps a non-2xx response by the bridge's machine-readable `code`.
    /// A 403 without a bridge error body comes from Cloudflare Access in front of the bridge.
    static func from(status: Int, body: Data, retryAfter: Int? = nil) -> BridgeError {
        let decoded = try? JSONDecoder().decode(ErrorBody.self, from: body)
        let message = decoded?.error ?? HTTPURLResponse.localizedString(forStatusCode: status)
        switch decoded?.code {
        case "unauthorized": return .unauthorized
        case "login_required": return .loginRequired
        case "device_revoked": return .deviceRevoked
        case "invalid_credentials": return .invalidCredentials
        case "locked": return .locked(retryAfter: retryAfter)
        case "sso_unavailable": return .ssoUnavailable
        case "sso_denied": return .ssoDenied
        case "not_configured": return .notConfigured
        case "rate_limited": return .tooManyRequests
        case "precondition_failed": return .preconditionFailed(code: decoded?.reason ?? "precondition_failed", message: message)
        case "conflict": return .conflict
        case "partial_result": return .partialResult
        case "too_large": return .tooLarge
        case "not_found": return .notFound
        default: break
        }
        switch status {
        case 401: return .unauthorized
        case 403 where decoded == nil: return .accessDenied
        case 404: return .notFound
        case 409: return .notConfigured
        case 412: return .preconditionFailed(code: "precondition_failed", message: message)
        case 413: return .tooLarge
        case 429: return .tooManyRequests
        default: return .server(status: status, message: message)
        }
    }
}
