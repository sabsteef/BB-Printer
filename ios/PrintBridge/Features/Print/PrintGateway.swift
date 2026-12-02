import Foundation

/// How the print sheet reaches the bridge: the session builds a fresh client per call and routes "log in again"
/// errors; tests substitute a fake.
protocol PrintGateway {
    var canControl: Bool { get }
    func requestLogin()
    func call<T>(_ work: (any PrintAPI) async throws -> T) async throws -> T
}

struct SessionPrintGateway: PrintGateway {
    let session: BridgeSession

    var canControl: Bool { session.isTrusted }
    func requestLogin() { session.requestLogin() }

    func call<T>(_ work: (any PrintAPI) async throws -> T) async throws -> T {
        try await session.call { client in try await work(client) }
    }
}
