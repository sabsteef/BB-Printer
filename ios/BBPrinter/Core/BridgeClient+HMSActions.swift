import Foundation

/// Body of POST /api/v1/hms/actions: the message plus exactly one of `action_id` or `action: "dismiss"`.
nonisolated struct HMSActionRequest: Encodable, Sendable, Equatable {
    let code: String
    let kind: String
    var actionID: Int?
    var action: String?

    enum CodingKeys: String, CodingKey { case code, kind, actionID = "action_id", action }

    static func id(_ id: Int, for message: HMSMessage) -> Self {
        Self(code: message.code, kind: message.kind, actionID: id, action: nil)
    }

    static func dismiss(_ message: HMSMessage) -> Self {
        Self(code: message.code, kind: message.kind, actionID: nil, action: "dismiss")
    }
}

nonisolated extension BridgeClient {
    /// Needs the device token. A 404 means the message is no longer active (stale button).
    func perform(_ request: HMSActionRequest) async throws {
        try await send(json: request, to: "api/v1/hms/actions")
    }
}
