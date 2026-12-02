import Foundation
@testable import PrintBridge

/// An in-process bridge: URLProtocol answers requests to its unique host from canned replies.
/// A path can be held so a test decides when (and after what) the answer arrives.
nonisolated final class StubServer: @unchecked Sendable {
    struct Reply {
        var status = 200
        var headers: [String: String] = [:]
        var body = ""
        var failure: URLError?
    }

    let host = "\(UUID().uuidString.lowercased()).example.com"
    private let lock = NSLock()
    private var replies: [String: Reply] = [:]
    private var held: Set<String> = []
    private var waiting: [String: [StubProtocol]] = [:]
    private var requests: [URLRequest] = []

    init() { StubProtocol.register(self) }
    deinit { StubProtocol.unregister(host: host) }

    func reply(_ path: String, _ reply: Reply) { lock.withLock { replies[path] = reply } }
    func reply(_ path: String, json: String, status: Int = 200) { reply(path, Reply(status: status, body: json)) }
    func hold(_ path: String) { lock.withLock { _ = held.insert(path) } }

    /// Lets every held request for `path` through with the stored reply.
    func release(_ path: String) {
        let (protocols, reply) = lock.withLock { () -> ([StubProtocol], Reply) in
            held.remove(path)
            return (waiting.removeValue(forKey: path) ?? [], replies[path] ?? Reply(status: 404))
        }
        for proto in protocols { proto.deliver(reply) }
    }

    func waitingCount(_ path: String) -> Int { lock.withLock { waiting[path]?.count ?? 0 } }
    func requests(to path: String) -> [URLRequest] { lock.withLock { requests.filter { $0.url?.path == path } } }

    var config: BridgeConfig {
        BridgeConfig(baseURL: URL(string: "https://\(host)")!, accessClientID: "", accessClientSecret: "",
                     token: String(repeating: "b", count: 64), deviceToken: nil)
    }

    var urlSession: URLSession {
        let configuration = URLSessionConfiguration.ephemeral
        configuration.protocolClasses = [StubProtocol.self]
        return URLSession(configuration: configuration)
    }

    fileprivate func handle(_ proto: StubProtocol) {
        let path = proto.request.url?.path ?? ""
        let reply: Reply? = lock.withLock {
            requests.append(proto.request)
            if held.contains(path) {
                waiting[path, default: []].append(proto)
                return nil
            }
            return replies[path] ?? Reply(status: 404, body: #"{"error":"no stub","code":"not_found"}"#)
        }
        if let reply { proto.deliver(reply) }
    }

    /// A client for `config` that talks to this server.
    func client(_ config: BridgeConfig) -> BridgeClient { BridgeClient(config: config, session: urlSession) }
}

nonisolated final class StubProtocol: URLProtocol, @unchecked Sendable {
    nonisolated(unsafe) private static var servers: [String: StubServer] = [:]
    private static let lock = NSLock()

    static func register(_ server: StubServer) { lock.withLock { servers[server.host] = server } }
    static func unregister(host: String) { lock.withLock { _ = servers.removeValue(forKey: host) } }
    private static func server(for request: URLRequest) -> StubServer? {
        guard let host = request.url?.host() else { return nil }
        return lock.withLock { servers[host] }
    }

    override class func canInit(with request: URLRequest) -> Bool { server(for: request) != nil }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
    override func stopLoading() {}

    override func startLoading() {
        guard let server = Self.server(for: request) else {
            client?.urlProtocol(self, didFailWithError: URLError(.cannotFindHost))
            return
        }
        server.handle(self)
    }

    fileprivate func deliver(_ reply: StubServer.Reply) {
        if let failure = reply.failure {
            client?.urlProtocol(self, didFailWithError: failure)
            return
        }
        let response = HTTPURLResponse(url: request.url!, statusCode: reply.status, httpVersion: "HTTP/1.1",
                                       headerFields: reply.headers)!
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: Data(reply.body.utf8))
        client?.urlProtocolDidFinishLoading(self)
    }
}
