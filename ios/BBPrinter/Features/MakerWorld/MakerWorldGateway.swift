import Foundation

/// How the MakerWorld models reach the bridge; tests substitute a fake.
protocol MakerWorldGateway {
    var canControl: Bool { get }
    func requestLogin()
    func call<T>(_ work: (any MakerWorldAPI) async throws -> T) async throws -> T
}

struct SessionMakerWorldGateway: MakerWorldGateway {
    let session: BridgeSession

    var canControl: Bool { session.isTrusted }
    func requestLogin() { session.requestLogin() }

    func call<T>(_ work: (any MakerWorldAPI) async throws -> T) async throws -> T {
        try await session.call { client in try await work(client) }
    }
}
