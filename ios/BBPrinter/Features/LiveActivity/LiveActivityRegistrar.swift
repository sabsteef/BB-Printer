import Foundation

/// Tells the bridge which push tokens this device holds. Needs the device login (non-GET calls);
/// without it every call is skipped silently and `LiveActivityController` retries after login.
struct LiveActivityRegistrar {
    let session: BridgeSession

    static func hex(_ token: Data) -> String {
        token.map { String(format: "%02x", $0) }.joined()
    }

    /// Returns true when the bridge accepted the token.
    @discardableResult
    func register(kind: String, token: Data, activityID: String? = nil) async -> Bool {
        guard session.isTrusted else { return false }
        let body = LiveActivityTokenBody(kind: kind, token: Self.hex(token), activityID: activityID)
        do {
            try await session.call { try await $0.registerLiveActivityToken(body) }
            return true
        } catch {
            return false
        }
    }

    @discardableResult
    func unregister(activityID: String) async -> Bool {
        guard session.isTrusted else { return false }
        do {
            try await session.call { try await $0.deleteLiveActivityToken(activityID: activityID) }
            return true
        } catch {
            return false
        }
    }
}
