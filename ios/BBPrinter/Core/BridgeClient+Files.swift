import Foundation

/// What the Files feature needs from the bridge. `BridgeClient` is the real one; tests use a fake.
nonisolated protocol FilesAPI: Sendable {
    func files(storage: FileStorage, dir: FileDirectory) async throws -> FileListing
    func meta(storage: FileStorage, dir: FileDirectory, name: String) async throws -> MetaResult
    func thumbnail(storage: FileStorage, dir: FileDirectory, name: String, plate: Int) async throws -> Data
    func delete(storage: FileStorage, dir: FileDirectory, name: String) async throws
    func upload(fileURL: URL, name: String, storage: FileStorage, overwrite: Bool,
                progress: @escaping @Sendable (Double) -> Void) async throws -> UploadAccepted
    func uploadStatus(id: String) async throws -> UploadJob
}

/// Endpoints for printer storage: list, delete, upload, 3MF metadata and plate thumbnails (/api/v1/files).
nonisolated extension BridgeClient: FilesAPI {
    /// An upload can run a long time between body chunks while the bridge validates; this is the idle limit.
    static let uploadIdleTimeout: TimeInterval = 120

    func files(storage: FileStorage = .usb, dir: FileDirectory = .root) async throws -> FileListing {
        let query = [URLQueryItem(name: "storage", value: storage.rawValue), URLQueryItem(name: "dir", value: dir.rawValue)]
        return try await decode(FileListing.self, from: makeRequest("api/v1/files", query: query))
    }

    func meta(storage: FileStorage, dir: FileDirectory, name: String) async throws -> MetaResult {
        let request = fileRequest(storage: storage, dir: dir, name: name, suffix: ["meta"])
        let (body, response) = try await session.data(for: request)
        try Self.check(response, body: body)
        if (response as? HTTPURLResponse)?.statusCode == 202 { return .fetching }
        do {
            return .ready(try JSONDecoder().decode(FileMeta.self, from: body))
        } catch {
            throw BridgeError.invalidResponse
        }
    }

    func thumbnail(storage: FileStorage, dir: FileDirectory, name: String, plate: Int) async throws -> Data {
        let request = fileRequest(storage: storage, dir: dir, name: name, suffix: ["plates", String(plate), "thumbnail.png"])
        let (body, response) = try await session.data(for: request)
        try Self.check(response, body: body)
        // 202 means "still fetching" and carries JSON, not an image.
        if (response as? HTTPURLResponse)?.statusCode == 202 { throw FilesError.notReady }
        guard body.starts(with: FilesError.pngSignature) else { throw FilesError.notPNG }
        return body
    }

    func delete(storage: FileStorage, dir: FileDirectory, name: String) async throws {
        _ = try await data(for: fileRequest(storage: storage, dir: dir, name: name, method: "DELETE"))
    }

    /// Streams `fileURL` to the bridge as the raw body (the session sets Content-Length from the file).
    /// `progress` reports 0...1 of the bytes handed to the network; the bridge then pushes on to the printer,
    /// which `uploadStatus(id:)` reports.
    func upload(fileURL: URL, name: String, storage: FileStorage = .usb, overwrite: Bool = false,
                progress: @escaping @Sendable (Double) -> Void) async throws -> UploadAccepted {
        var request = makeRequest("api/v1/files", method: "PUT")
        let target = Self.fileURL(base: url("api/v1/files"), components: [storage.rawValue, name])
        request.url = overwrite ? target.appending(queryItems: [URLQueryItem(name: "overwrite", value: "true")]) : target
        request.setValue("application/octet-stream", forHTTPHeaderField: "Content-Type")
        request.timeoutInterval = Self.uploadIdleTimeout
        let delegate = UploadProgressDelegate(onProgress: progress)
        let (body, response) = try await session.upload(for: request, fromFile: fileURL, delegate: delegate)
        try Self.check(response, body: body)
        do {
            return try JSONDecoder().decode(UploadAccepted.self, from: body)
        } catch {
            throw BridgeError.invalidResponse
        }
    }

    func uploadStatus(id: String) async throws -> UploadJob {
        var request = makeRequest("api/v1/files/uploads")
        request.url = Self.fileURL(base: url("api/v1/files/uploads"), components: [id])
        return try await decode(UploadJob.self, from: request)
    }

    // MARK: - URLs

    /// `/api/v1/files/{storage}/{dir}/{name}[/suffix...]`. Each segment is percent-encoded on its own, so a name
    /// like `a b#1.3mf` or `100%.3mf` can never change the route or the query.
    func fileRequest(storage: FileStorage, dir: FileDirectory, name: String, suffix: [String] = [], method: String = "GET") -> URLRequest {
        var request = makeRequest("api/v1/files", method: method)
        request.url = Self.fileURL(base: url("api/v1/files"), components: [storage.rawValue, dir.rawValue, name] + suffix)
        return request
    }

    static func fileURL(base: URL, components: [String]) -> URL {
        // `appending(component:)` percent-encodes "/" too, so a name stays one path segment.
        components.reduce(base) { $0.appending(component: $1) }
    }
}

/// Reports upload progress and keeps the same-origin rule for redirects (a per-task delegate replaces the session's).
nonisolated final class UploadProgressDelegate: NSObject, URLSessionTaskDelegate, Sendable {
    private let onProgress: @Sendable (Double) -> Void

    init(onProgress: @escaping @Sendable (Double) -> Void) { self.onProgress = onProgress }

    func urlSession(_ session: URLSession, task: URLSessionTask, didSendBodyData bytesSent: Int64,
                    totalBytesSent: Int64, totalBytesExpectedToSend: Int64) {
        guard totalBytesExpectedToSend > 0 else { return }
        onProgress(min(1, Double(totalBytesSent) / Double(totalBytesExpectedToSend)))
    }

    func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
                    newRequest request: URLRequest, completionHandler: @escaping @Sendable (URLRequest?) -> Void) {
        completionHandler(SameOriginRedirects.allows(from: task.originalRequest?.url, to: request.url) ? request : nil)
    }
}
