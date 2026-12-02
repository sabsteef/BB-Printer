import Foundation

nonisolated struct PrinterSettings: Codable, Sendable, Equatable {
    var configured: Bool
    var host: String?
    var serial: String?
    /// True when the bridge holds an access code. The code itself is never returned.
    var accessCodeSet: Bool?

    enum CodingKeys: String, CodingKey {
        case configured, host, serial
        case accessCodeSet = "access_code_set"
    }
}

nonisolated extension BridgeClient {
    func printer() async throws -> PrinterSettings {
        try await decode(PrinterSettings.self, from: makeRequest("api/v1/printer"))
    }

    /// An empty `accessCode` keeps the code stored on the bridge. `pinSHA256` is the certificate
    /// fingerprint the user confirmed; the bridge pins it when it saves.
    func setPrinter(host: String, serial: String, accessCode: String, pinSHA256: String? = nil) async throws {
        var body = ["host": host, "serial": serial]
        if !accessCode.isEmpty { body["access_code"] = accessCode }
        if let pinSHA256 { body["pin_sha256"] = pinSHA256 }
        try await sendManagement(json: body, to: "api/v1/printer", method: "PUT")
    }
}
