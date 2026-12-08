import Foundation

/// One object on the plate being printed. LIVE: ids are the 3MF identify_id; never checked against a real H2D.
nonisolated struct JobObject: Decodable, Sendable, Equatable, Identifiable {
    let id: Int
    let name: String
    let skipped: Bool
}

nonisolated struct JobObjects: Decodable, Sendable, Equatable {
    let job: String
    let plate: Int
    let objects: [JobObject]
}

nonisolated struct SkipObjectsRequest: Codable, Sendable { let ids: [Int] }

nonisolated extension BridgeClient {
    /// The objects of the running job, read from its 3MF on the bridge.
    func jobObjects() async throws -> JobObjects {
        try await decode(JobObjects.self, from: makeRequest("api/v1/print/objects"))
    }

    /// Needs the device token. Skipping cannot be undone for the running print.
    func skipObjects(ids: [Int]) async throws {
        try await send(json: SkipObjectsRequest(ids: ids), to: "api/v1/print/objects/skip")
    }
}
