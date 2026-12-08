import Foundation

/// Bridge refusals of the management routes that carry a machine-readable `reason`.
nonisolated enum ManagementError: LocalizedError, Equatable {
    case accessCodeRequired, accessCodeRejected, certChanged, unreachable
    case tooShort, tooLong, sameAsUsername, sameAsCurrent, invalidPassword
    case notLocalAccount

    var errorDescription: String? {
        switch self {
        case .accessCodeRequired: String(localized: "Enter the access code.")
        case .accessCodeRejected: String(localized: "The printer rejects this access code. Check the code on the printer's screen.")
        case .certChanged: String(localized: "The printer's certificate differs from the one you confirmed. Test the connection again.")
        case .unreachable: String(localized: "The bridge cannot reach the printer. Check the IP address and that the printer is on.")
        case .tooShort: String(localized: "The new password is too short (at least 12 characters).")
        case .tooLong: String(localized: "The new password is too long (at most 128 characters).")
        case .sameAsUsername: String(localized: "The password must not be the same as your username.")
        case .sameAsCurrent: String(localized: "Choose a password that differs from the current one.")
        case .invalidPassword: String(localized: "The new password contains invalid characters.")
        case .notLocalAccount: String(localized: "This device is signed in with SSO and has no password on the bridge.")
        }
    }

    static func from(reason: String?) -> ManagementError? {
        switch reason {
        case "access_code_required": .accessCodeRequired
        case "access_code_rejected": .accessCodeRejected
        case "cert_changed": .certChanged
        case "unreachable": .unreachable
        case "too_short": .tooShort
        case "too_long": .tooLong
        case "same_as_username": .sameAsUsername
        case "same_as_current": .sameAsCurrent
        case "invalid": .invalidPassword
        case "not_local_account": .notLocalAccount
        default: nil
        }
    }
}

/// How a host's certificate compares with the pin stored on the bridge.
nonisolated enum PinState: String, Decodable, Sendable {
    case newHost = "new_host"
    case match
    case mismatch
}

nonisolated struct PrinterCheckResult: Decodable, Sendable, Equatable {
    let fingerprint: String
    let pinState: PinState
    let accessCodeOK: Bool

    enum CodingKeys: String, CodingKey {
        case fingerprint
        case pinState = "pin_state"
        case accessCodeOK = "access_code_ok"
    }
}

nonisolated struct BridgeDevice: Decodable, Sendable, Equatable, Identifiable {
    let id: String
    let name: String
    let created: Date
    let lastSeen: Date
    let method: String
    let current: Bool

    enum CodingKeys: String, CodingKey {
        case id, name, created, method, current
        case lastSeen = "last_seen"
    }

    var methodText: String { method == "sso" ? "SSO" : String(localized: "Password") }
}

nonisolated extension BridgeClient {
    /// Like `send` but keeps the bridge's `reason` for the management routes.
    @discardableResult
    func sendManagement(json value: some Encodable, to path: String, method: String) async throws -> Data {
        try await managementData(for: jsonRequest(value, to: path, method: method))
    }

    func managementData(for request: URLRequest) async throws -> Data {
        let (data, response) = try await session.data(for: request)
        do {
            try Self.check(response, body: data)
        } catch let error as BridgeError {
            struct Body: Decodable { let reason: String? }
            if let body = try? JSONDecoder().decode(Body.self, from: data),
               let refined = ManagementError.from(reason: body.reason) {
                throw refined
            }
            throw error
        }
        return data
    }

    /// Step one (no fingerprint) only reads the printer certificate; step two sends the access code
    /// over a connection pinned to `fingerprint`, which the user confirmed.
    func checkPrinter(host: String, serial: String, accessCode: String, fingerprint: String?) async throws -> PrinterCheckResult {
        var body = ["host": host, "serial": serial]
        if !accessCode.isEmpty { body["access_code"] = accessCode }
        if let fingerprint { body["fingerprint"] = fingerprint }
        let data = try await managementData(for: jsonRequest(body, to: "api/v1/printer/check"))
        do { return try JSONDecoder().decode(PrinterCheckResult.self, from: data) } catch { throw BridgeError.invalidResponse }
    }

    func devices() async throws -> [BridgeDevice] {
        struct Reply: Decodable { let devices: [BridgeDevice] }
        // GET: the bridge reads the device token from the header, so send it explicitly.
        let data = try await managementData(for: makeRequest("api/v1/devices", sendDeviceToken: true))
        do { return try Self.managementDecoder.decode(Reply.self, from: data).devices } catch { throw BridgeError.invalidResponse }
    }

    func revokeDevice(id: String) async throws {
        _ = try await managementData(for: makeRequest("api/v1/devices/\(id)", method: "DELETE"))
    }

    func changePassword(current: String, new: String, revokeOtherDevices: Bool) async throws {
        struct Body: Encodable {
            let current: String
            let new: String
            let revokeOtherDevices: Bool
            enum CodingKeys: String, CodingKey { case current, new; case revokeOtherDevices = "revoke_other_devices" }
        }
        try await sendManagement(json: Body(current: current, new: new, revokeOtherDevices: revokeOtherDevices),
                                 to: "api/v1/users/me/password", method: "PUT")
    }

    /// Go writes RFC 3339 times with a variable number of fractional digits.
    static var managementDecoder: JSONDecoder {
        let decoder = JSONDecoder()
        decoder.dateDecodingStrategy = .custom { decoder in
            let text = try decoder.singleValueContainer().decode(String.self)
            if let date = try? Date.ISO8601FormatStyle(includingFractionalSeconds: true).parse(text) { return date }
            if let date = try? Date.ISO8601FormatStyle().parse(text) { return date }
            throw DecodingError.dataCorrupted(.init(codingPath: [], debugDescription: "bad date"))
        }
        return decoder
    }
}
