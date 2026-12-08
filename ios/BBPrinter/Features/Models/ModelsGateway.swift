import Foundation

/// How the Models tab reaches the bridge; tests substitute a fake.
protocol ModelsGateway {
    var canControl: Bool { get }
    func requestLogin()
    func call<T>(_ work: (any MakerWorldBrowseAPI) async throws -> T) async throws -> T
}

struct SessionModelsGateway: ModelsGateway {
    let session: BridgeSession

    var canControl: Bool { session.isTrusted }
    func requestLogin() { session.requestLogin() }

    func call<T>(_ work: (any MakerWorldBrowseAPI) async throws -> T) async throws -> T {
        try await session.call { client in try await work(client) }
    }
}

/// Texts for what can go wrong while browsing.
enum ModelsText {
    /// True when the account (not the device login) is the problem.
    static func needsAccount(_ error: any Error) -> Bool {
        if case BridgeError.preconditionFailed(let code, _) = error { return code == "token_missing" || code == "token_rejected" }
        return false
    }

    static func message(for error: any Error) -> String {
        if let bridge = error as? BridgeError, bridge.requiresLogin { return bridge.errorDescription ?? String(localized: "Sign in to continue.") }
        if case BridgeError.preconditionFailed(let code, _) = error {
            switch code {
            case "token_missing": return String(localized: "Sign in to MakerWorld to browse models.")
            case "token_rejected": return String(localized: "MakerWorld rejects your login. Sign in again.")
            default: break
            }
        }
        switch error {
        case BridgeError.notFound: return String(localized: "This model was not found on MakerWorld.")
        case BridgeError.tooManyRequests: return String(localized: "Please wait: too many requests were made.")
        case BridgeError.server(502, _): return String(localized: "MakerWorld is not reachable right now. Try again later.")
        case BridgeError.notConfigured: return String(localized: "MakerWorld is not enabled on the bridge.")
        default: return (error as? LocalizedError)?.errorDescription ?? String(localized: "Loading failed.")
        }
    }
}

extension Int {
    /// 1_250 -> "1,3K" in the user's locale.
    var compactCount: String { formatted(.number.notation(.compactName).precision(.fractionLength(0...1))) }
}

extension Int {
    /// Seconds as "2 hr, 5 min" / "45 min" in the user's locale.
    var printDurationText: String {
        guard self > 0 else { return String(localized: "unknown") }
        let minutes = Swift.max(1, (self + 30) / 60)
        return Duration.seconds(minutes * 60).formatted(.units(allowed: [.hours, .minutes], width: .abbreviated))
    }
}
