import Foundation

/// Talks to the bridge API. Every request carries the Cloudflare Access headers (when set)
/// and the bridge bearer token. Feature endpoints live in `BridgeClient+<Feature>.swift`.
nonisolated struct BridgeClient: Sendable {
    let config: BridgeConfig
    var session: URLSession = SameOriginRedirects.session

    /// Headers also needed by AVPlayer for the camera stream.
    var authHeaders: [String: String] {
        var headers = ["Authorization": "Bearer \(config.token)"]
        if !config.accessClientID.isEmpty {
            headers["CF-Access-Client-Id"] = config.accessClientID
            headers["CF-Access-Client-Secret"] = config.accessClientSecret
        }
        return headers
    }

    func url(_ path: String, query: [URLQueryItem] = []) -> URL {
        let url = config.baseURL.appending(path: path)
        return query.isEmpty ? url : url.appending(queryItems: query)
    }

    /// `sendDeviceToken` defaults to "only on non-GET requests"; `info()` overrides it because the
    /// bridge derives `device_trusted` from the header on a GET.
    func makeRequest(_ path: String, query: [URLQueryItem] = [], method: String = "GET", body: Data? = nil,
                     sendDeviceToken: Bool? = nil) -> URLRequest {
        var request = URLRequest(url: url(path, query: query), timeoutInterval: 20)
        request.httpMethod = method
        request.httpBody = body
        for (name, value) in authHeaders {
            request.setValue(value, forHTTPHeaderField: name)
        }
        if sendDeviceToken ?? (method != "GET"), let deviceToken = config.deviceToken, !deviceToken.isEmpty {
            request.setValue(deviceToken, forHTTPHeaderField: "X-Device-Token")
        }
        if body != nil {
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        }
        return request
    }

    func jsonRequest(_ value: some Encodable, to path: String, method: String = "POST") throws -> URLRequest {
        makeRequest(path, method: method, body: try JSONEncoder().encode(value))
    }

    /// Sends `value` as a JSON body and returns the response body.
    @discardableResult
    func send(json value: some Encodable, to path: String, method: String = "POST") async throws -> Data {
        try await data(for: jsonRequest(value, to: path, method: method))
    }

    func data(for request: URLRequest) async throws -> Data {
        let (data, response) = try await session.data(for: request)
        try Self.check(response, body: data)
        return data
    }

    func decode<T: Decodable>(_ type: T.Type, from request: URLRequest) async throws -> T {
        let body = try await data(for: request)
        do {
            return try JSONDecoder().decode(type, from: body)
        } catch {
            throw BridgeError.invalidResponse
        }
    }

    static func check(_ response: URLResponse, body: Data) throws {
        guard let http = response as? HTTPURLResponse else { throw BridgeError.invalidResponse }
        guard (200..<300).contains(http.statusCode) else {
            let retryAfter = http.value(forHTTPHeaderField: "Retry-After").flatMap { Int($0) }
            throw BridgeError.from(status: http.statusCode, body: body, retryAfter: retryAfter)
        }
    }
}

/// Refuses redirects to another scheme, host or port, so the bearer token and `CF-Access-*`
/// headers are never replayed to a different server.
nonisolated final class SameOriginRedirects: NSObject, URLSessionTaskDelegate, Sendable {
    /// The session every `BridgeClient` uses unless told otherwise.
    static let session = URLSession(configuration: .default, delegate: SameOriginRedirects(), delegateQueue: nil)

    static func allows(from original: URL?, to target: URL?) -> Bool {
        guard let original, let target,
              let scheme = original.scheme?.lowercased(), scheme == target.scheme?.lowercased(),
              let host = original.host()?.lowercased(), host == target.host()?.lowercased()
        else { return false }
        return original.port == target.port
    }

    func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
                    newRequest request: URLRequest, completionHandler: @escaping @Sendable (URLRequest?) -> Void) {
        completionHandler(Self.allows(from: task.originalRequest?.url, to: request.url) ? request : nil)
    }
}
