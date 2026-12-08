import Foundation

/// What the bridge reports about its APNs setup. The `.p8` key is never returned.
nonisolated struct APNsSettings: Decodable, Sendable, Equatable {
    var configured: Bool
    var keyID: String?
    var teamID: String?
    var bundleID: String?
    var environment: String?
    var environmentMismatchSuspected: Bool?

    enum CodingKeys: String, CodingKey {
        case configured, environment
        case keyID = "key_id"
        case teamID = "team_id"
        case bundleID = "bundle_id"
        case environmentMismatchSuspected = "environment_mismatch_suspected"
    }
}

/// Body of `PUT /api/v1/settings/apns`. Write-only secret: `p8` is sent once and never kept on the device.
nonisolated struct APNsUpload: Encodable, Sendable {
    let keyID: String
    let teamID: String
    let bundleID: String
    let environment: String
    let p8: String

    enum CodingKeys: String, CodingKey {
        case environment, p8
        case keyID = "key_id"
        case teamID = "team_id"
        case bundleID = "bundle_id"
    }
}

nonisolated struct LiveActivityTokenBody: Encodable, Sendable, Equatable {
    let kind: String
    let token: String
    let activityID: String?

    enum CodingKeys: String, CodingKey {
        case kind, token
        case activityID = "activity_id"
    }
}

nonisolated extension BridgeClient {
    func apnsSettings() async throws -> APNsSettings {
        try await decode(APNsSettings.self, from: makeRequest("api/v1/settings/apns"))
    }

    func setAPNs(_ upload: APNsUpload) async throws {
        try await send(json: upload, to: "api/v1/settings/apns", method: "PUT")
    }

    func deleteAPNs() async throws {
        try await data(for: makeRequest("api/v1/settings/apns", method: "DELETE"))
    }

    func registerLiveActivityToken(_ body: LiveActivityTokenBody) async throws {
        try await send(json: body, to: "api/v1/live-activities/tokens")
    }

    func deleteLiveActivityToken(activityID: String) async throws {
        let id = activityID.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? activityID
        try await data(for: makeRequest("api/v1/live-activities/tokens/\(id)", method: "DELETE"))
    }
}
