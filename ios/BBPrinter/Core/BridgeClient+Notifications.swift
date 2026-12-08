import Foundation

/// The per-event switches of the ntfy settings.
nonisolated struct NtfyEvents: Codable, Sendable, Equatable {
    var printStarted = false
    var printFinished = true
    var printFailed = true
    var printPaused = false
    var hmsError = true
    var hmsWarning = false
    var filamentRunout = true
    var newDevice = true
    var lockout = true

    enum CodingKeys: String, CodingKey {
        case printStarted = "print_started"
        case printFinished = "print_finished"
        case printFailed = "print_failed"
        case printPaused = "print_paused"
        case hmsError = "hms_error"
        case hmsWarning = "hms_warning"
        case filamentRunout = "filament_runout"
        case newDevice = "new_device"
        case lockout
    }
}

/// What the bridge reports about its ntfy setup. The token is never returned, only `tokenSet`.
nonisolated struct NtfySettings: Decodable, Sendable, Equatable {
    var configured: Bool
    var server: String
    var topic: String
    var tokenSet: Bool
    var defaultPriority: Int
    var events: NtfyEvents
    var attachSnapshotOnFinish: Bool
    /// Language the bridge writes notification texts in; absent on older bridges.
    var language: String?

    enum CodingKeys: String, CodingKey {
        case configured, server, topic, events, language
        case tokenSet = "token_set"
        case defaultPriority = "default_priority"
        case attachSnapshotOnFinish = "attach_snapshot_on_finish"
    }
}

/// What a save does with the stored ntfy token: leave it, remove it or replace it.
nonisolated enum NtfyTokenChange: Sendable, Equatable {
    case keep, clear
    case set(String)
}

/// Body of `PUT /api/v1/settings/ntfy`. The token is write-only: absent keeps it, "" clears it.
nonisolated struct NtfyUpload: Encodable, Sendable, Equatable {
    var server: String
    var topic: String
    var token: NtfyTokenChange
    var defaultPriority: Int
    var events: NtfyEvents
    var attachSnapshotOnFinish: Bool
    /// Phone language ("nl" or "en"), so the bridge writes notifications in it.
    var language: String = AppLanguage.code

    enum CodingKeys: String, CodingKey {
        case server, topic, token, events, language
        case defaultPriority = "default_priority"
        case attachSnapshotOnFinish = "attach_snapshot_on_finish"
    }

    func encode(to encoder: any Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(server, forKey: .server)
        try c.encode(topic, forKey: .topic)
        switch token {
        case .keep: break
        case .clear: try c.encode("", forKey: .token)
        case .set(let value): try c.encode(value, forKey: .token)
        }
        try c.encode(defaultPriority, forKey: .defaultPriority)
        try c.encode(events, forKey: .events)
        try c.encode(attachSnapshotOnFinish, forKey: .attachSnapshotOnFinish)
        try c.encode(language, forKey: .language)
    }
}

/// Endpoints for push notification settings (/api/v1/settings/ntfy).
nonisolated extension BridgeClient {
    func ntfySettings() async throws -> NtfySettings {
        // The topic acts as a password on public servers, so reading needs the device login too.
        try await decode(NtfySettings.self, from: makeRequest("api/v1/settings/ntfy", sendDeviceToken: true))
    }

    func setNtfy(_ upload: NtfyUpload) async throws -> NtfySettings {
        let body = try await send(json: upload, to: "api/v1/settings/ntfy", method: "PUT")
        guard let settings = try? JSONDecoder().decode(NtfySettings.self, from: body) else { throw BridgeError.invalidResponse }
        return settings
    }

    func deleteNtfy() async throws {
        try await data(for: makeRequest("api/v1/settings/ntfy", method: "DELETE"))
    }

    func sendNtfyTest() async throws {
        try await data(for: makeRequest("api/v1/settings/ntfy/test", method: "POST"))
    }
}
