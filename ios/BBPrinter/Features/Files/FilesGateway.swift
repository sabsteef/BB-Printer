import Foundation

/// How the Files models reach the bridge. The session implementation builds a fresh client per call and
/// routes "log in again" errors; tests substitute a fake.
protocol FilesGateway {
    /// Whether this device may send non-GET requests (upload, delete).
    var canControl: Bool { get }
    func requestLogin()
    func call<T>(_ work: (any FilesAPI) async throws -> T) async throws -> T
    /// Reaches the print endpoints; the default has none, so a test gateway needs no print support.
    var printGateway: (any PrintGateway)? { get }
}

extension FilesGateway {
    var printGateway: (any PrintGateway)? { nil }
}

struct SessionFilesGateway: FilesGateway {
    let session: BridgeSession

    var canControl: Bool { session.isTrusted }
    var printGateway: (any PrintGateway)? { SessionPrintGateway(session: session) }
    func requestLogin() { session.requestLogin() }

    func call<T>(_ work: (any FilesAPI) async throws -> T) async throws -> T {
        try await session.call { client in try await work(client) }
    }
}
