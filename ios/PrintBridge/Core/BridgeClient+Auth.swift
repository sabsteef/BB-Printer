import Foundation

/// What the bridge returns after a successful login. The token is a secret: never log it.
nonisolated struct DeviceCredential: Decodable, Sendable {
    let deviceID: String
    let deviceToken: String
    enum CodingKeys: String, CodingKey {
        case deviceID = "device_id"
        case deviceToken = "device_token"
    }
}

/// Login endpoints (/api/v1/auth). Login and SSO exchange are the only POSTs that need no device token.
nonisolated extension BridgeClient {
    func login(username: String, password: String, deviceName: String) async throws -> DeviceCredential {
        let body = ["username": username, "password": password, "device_name": deviceName]
        return try await decode(DeviceCredential.self, from: jsonRequest(body, to: "api/v1/auth/login"))
    }

    func ssoLogin(code: String, verifier: String, nonce: String, deviceName: String) async throws -> DeviceCredential {
        let body = ["code": code, "verifier": verifier, "nonce": nonce, "device_name": deviceName]
        return try await decode(DeviceCredential.self, from: jsonRequest(body, to: "api/v1/auth/sso"))
    }

    /// Revokes this device's token on the bridge.
    func logout() async throws {
        _ = try await data(for: makeRequest("api/v1/auth/logout", method: "POST"))
    }

    /// The browser leg of SSO: the bridge answers with a redirect to `printbridge://sso?code&state`.
    func ssoStartURL(challenge: String, state: String, nonce: String) -> URL {
        url("sso/start", query: [URLQueryItem(name: "challenge", value: challenge),
                                 URLQueryItem(name: "state", value: state),
                                 URLQueryItem(name: "nonce", value: nonce)])
    }
}
