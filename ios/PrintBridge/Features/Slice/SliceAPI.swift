import Foundation

/// What the slice flow needs from the bridge. `BridgeClient` is the real one; tests use a fake.
nonisolated protocol SliceAPI: Sendable {
    func slicerPresets() async throws -> SlicerPresets
    func printerSnapshot() async throws -> Snapshot
    func uploadSliceInput(fileURL: URL, name: String, progress: @escaping @Sendable (Double) -> Void) async throws -> SliceInput
    func createSlice(_ request: SliceRequest, idempotencyKey: String) async throws -> SliceCreated
    func sliceStatus(id: String) async throws -> SliceStatus
    func cancelSlice(id: String) async throws
}

/// How the slice flow reaches the bridge: the session builds a fresh client per call and routes "log in again"
/// errors; tests substitute a fake.
protocol SliceGateway {
    var canControl: Bool { get }
    func requestLogin()
    func call<T>(_ work: (any SliceAPI) async throws -> T) async throws -> T
}

struct SessionSliceGateway: SliceGateway {
    let session: BridgeSession

    var canControl: Bool { session.isTrusted }
    func requestLogin() { session.requestLogin() }

    func call<T>(_ work: (any SliceAPI) async throws -> T) async throws -> T {
        try await session.call { client in try await work(client) }
    }
}

/// Endpoints for slicing on the NAS (/api/v1/slicer, /api/v1/slices).
nonisolated extension BridgeClient: SliceAPI {
    /// Codes the generic error mapping already knows; every other `code` is the slicer's own.
    private static let genericCodes: Set<String> = [
        "unauthorized", "login_required", "device_revoked", "invalid_credentials", "locked", "sso_unavailable",
        "sso_denied", "not_configured", "rate_limited", "precondition_failed", "conflict", "partial_result",
        "too_large", "not_found"
    ]

    func slicerPresets() async throws -> SlicerPresets {
        try await sliceDecode(SlicerPresets.self, from: makeRequest("api/v1/slicer/presets"))
    }

    /// Streams the STL or 3MF as the raw body; the bridge answers with the plates it found.
    func uploadSliceInput(fileURL: URL, name: String, progress: @escaping @Sendable (Double) -> Void) async throws -> SliceInput {
        var request = makeRequest("api/v1/slices/inputs", query: [URLQueryItem(name: "name", value: name)], method: "POST")
        request.setValue("application/octet-stream", forHTTPHeaderField: "Content-Type")
        request.timeoutInterval = Self.uploadIdleTimeout
        let delegate = UploadProgressDelegate(onProgress: progress)
        let (body, response) = try await session.upload(for: request, fromFile: fileURL, delegate: delegate)
        try Self.checkSlice(response, body: body)
        return try Self.decodeSlice(SliceInput.self, from: body)
    }

    func createSlice(_ request: SliceRequest, idempotencyKey: String) async throws -> SliceCreated {
        let body: Data
        do { body = try JSONEncoder().encode(request) } catch { throw BridgeError.invalidResponse }
        var urlRequest = makeRequest("api/v1/slices", method: "POST", body: body)
        urlRequest.setValue(idempotencyKey, forHTTPHeaderField: "Idempotency-Key")
        return try await sliceDecode(SliceCreated.self, from: urlRequest)
    }

    func sliceStatus(id: String) async throws -> SliceStatus {
        try await sliceDecode(SliceStatus.self, from: sliceRequest(id: id, method: "GET"))
    }

    func cancelSlice(id: String) async throws {
        let (body, response) = try await session.data(for: sliceRequest(id: id, method: "DELETE"))
        try Self.checkSlice(response, body: body)
    }

    // MARK: - Helpers

    /// One path segment, percent-encoded on its own.
    func sliceRequest(id: String, method: String) -> URLRequest {
        var request = makeRequest("api/v1/slices", method: method)
        request.url = url("api/v1/slices").appending(component: id)
        return request
    }

    private func sliceDecode<T: Decodable>(_ type: T.Type, from request: URLRequest) async throws -> T {
        let (body, response) = try await session.data(for: request)
        try Self.checkSlice(response, body: body)
        return try Self.decodeSlice(type, from: body)
    }

    static func decodeSlice<T: Decodable>(_ type: T.Type, from body: Data) throws -> T {
        do { return try JSONDecoder().decode(type, from: body) } catch { throw BridgeError.invalidResponse }
    }

    /// Like `check`, but a refusal with one of the slicer's own codes (or a 507 disk-full) becomes a `SliceFailure`.
    static func checkSlice(_ response: URLResponse, body: Data) throws {
        guard let http = response as? HTTPURLResponse else { throw BridgeError.invalidResponse }
        guard !(200..<300).contains(http.statusCode) else { return }
        struct Body: Decodable { let code: String?; let message: String? }
        let decoded = try? JSONDecoder().decode(Body.self, from: body)
        let code = decoded?.code
        if let code, !genericCodes.contains(code) { throw SliceFailure(code: code, message: decoded?.message) }
        if code == nil, http.statusCode == 507 { throw SliceFailure(code: "disk_full") }
        if code == nil, http.statusCode == 409 { throw SliceFailure(code: "slicer_busy") }
        try check(response, body: body)
    }
}
