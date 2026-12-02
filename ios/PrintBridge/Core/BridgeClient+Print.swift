import Foundation

/// What the print sheet needs from the bridge. `BridgeClient` is the real one; tests use a fake.
nonisolated protocol PrintAPI: Sendable {
    func preview(storage: FileStorage, dir: FileDirectory, name: String, plate: Int) async throws -> PrintPreview
    func printerSnapshot() async throws -> Snapshot
    /// False when the bridge has print start switched off.
    func startAvailable() async throws -> Bool
    func startPrint(_ request: PrintStartRequest, idempotencyKey: String) async throws -> PrintResult
}

/// Endpoints for print start (/api/v1/prints).
nonisolated extension BridgeClient: PrintAPI {
    func preview(storage: FileStorage, dir: FileDirectory, name: String, plate: Int) async throws -> PrintPreview {
        let query = [URLQueryItem(name: "storage", value: storage.rawValue),
                     URLQueryItem(name: "dir", value: dir.rawValue),
                     URLQueryItem(name: "name", value: name),
                     URLQueryItem(name: "plate", value: String(plate))]
        let body = try await printData(for: makeRequest("api/v1/prints/preview", query: query, sendDeviceToken: true))
        return try decodePrint(PrintPreview.self, from: body)
    }

    func printerSnapshot() async throws -> Snapshot { try await state() }

    /// `/info` says whether print start is on. A bridge too old to say gets a POST it refuses before it looks at
    /// anything else (no Idempotency-Key, empty body): an enabled route answers 400, a switched-off one a bare 404.
    func startAvailable() async throws -> Bool {
        if let printStart = try await info().printStart { return printStart }
        do {
            _ = try await printData(for: makeRequest("api/v1/prints", method: "POST", body: Data()))
            return true
        } catch let failure as PrintFailure {
            return !failure.isStartDisabled
        }
    }

    func startPrint(_ request: PrintStartRequest, idempotencyKey: String) async throws -> PrintResult {
        let body: Data
        do { body = try JSONEncoder().encode(request) } catch { throw BridgeError.invalidResponse }
        var urlRequest = makeRequest("api/v1/prints", method: "POST", body: body)
        urlRequest.setValue(idempotencyKey, forHTTPHeaderField: "Idempotency-Key")
        return try decodePrint(PrintResult.self, from: await printData(for: urlRequest))
    }

    private func printData(for request: URLRequest) async throws -> Data {
        let (body, response) = try await session.data(for: request)
        guard let http = response as? HTTPURLResponse else { throw BridgeError.invalidResponse }
        guard (200..<300).contains(http.statusCode) else {
            let retryAfter = http.value(forHTTPHeaderField: "Retry-After").flatMap { Int($0) }
            throw PrintFailure.make(status: http.statusCode, body: body, retryAfter: retryAfter)
        }
        return body
    }

    private func decodePrint<T: Decodable>(_ type: T.Type, from body: Data) throws -> T {
        do { return try JSONDecoder().decode(type, from: body) } catch { throw BridgeError.invalidResponse }
    }
}
