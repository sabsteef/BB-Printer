import Foundation

nonisolated extension BridgeClient {
    /// Active printer problems with texts in `language` (falls back to English on the bridge).
    func problems(language: String) async throws -> [HMSMessage] {
        let request = makeRequest("api/v1/hms", query: [URLQueryItem(name: "lang", value: language)])
        return try await decode(HMSResponse.self, from: request).messages
    }
}
