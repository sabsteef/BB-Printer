import Foundation

/// An active printer problem with its text, as resolved by the bridge (GET /api/v1/hms).
nonisolated struct HMSMessage: Decodable, Sendable, Equatable, Identifiable {
    enum Severity: String, Decodable, Sendable {
        case fatal, serious, common, info, unknown

        init(from decoder: any Decoder) throws {
            self = Severity(rawValue: try decoder.singleValueContainer().decode(String.self)) ?? .unknown
        }
    }

    let kind: String
    let code: String
    let wikiCode: String
    let severity: Severity
    let text: String?
    /// Follow-up actions when the bridge lists them; empty from a bridge that does not (the app then derives them).
    var actions: [HMSAction] = []

    var id: String { kind + code }

    init(kind: String, code: String, wikiCode: String, severity: Severity, text: String?, actions: [HMSAction] = []) {
        self.kind = kind
        self.code = code
        self.wikiCode = wikiCode
        self.severity = severity
        self.text = text
        self.actions = actions
    }

    private enum CodingKeys: String, CodingKey { case kind, code, wikiCode, severity, text, actions }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        kind = try c.decode(String.self, forKey: .kind)
        code = try c.decode(String.self, forKey: .code)
        wikiCode = try c.decode(String.self, forKey: .wikiCode)
        severity = try c.decode(Severity.self, forKey: .severity)
        text = try c.decodeIfPresent(String.self, forKey: .text)
        actions = (try? c.decodeIfPresent([HMSAction].self, forKey: .actions)) ?? []
    }
}

/// One follow-up button the bridge lists for a message.
nonisolated struct HMSAction: Decodable, Sendable, Equatable {
    let id: Int
    let kind: String?
    let destructive: Bool?
}

nonisolated struct HMSResponse: Decodable, Sendable {
    let messages: [HMSMessage]
}
