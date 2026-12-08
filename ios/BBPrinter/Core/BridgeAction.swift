import Foundation

/// An allow-listed bridge action for POST /api/v1/commands. The conforming type's
/// encoded properties are the `params`; the wire body is `{"action": ..., "params": {...}}`.
nonisolated protocol BridgeAction: Encodable, Sendable {
    static var action: String { get }
}

nonisolated struct BridgeActionEnvelope<Params: BridgeAction>: Encodable, Sendable {
    let params: Params

    private enum CodingKeys: String, CodingKey { case action, params }

    func encode(to encoder: any Encoder) throws {
        var container = encoder.container(keyedBy: CodingKeys.self)
        try container.encode(Params.action, forKey: .action)
        try container.encode(params, forKey: .params)
    }
}

nonisolated extension BridgeAction {
    var envelope: BridgeActionEnvelope<Self> { BridgeActionEnvelope(params: self) }

    func body() throws -> Data {
        try JSONEncoder().encode(envelope)
    }
}
