import Foundation
import Observation

/// Sends control actions through the session and keeps the outcome text for the open sheet.
@Observable
final class ControlsModel {
    enum Outcome: Equatable {
        case sent(warning: String?)
        case failed(String)
    }

    private(set) var isBusy = false
    private(set) var outcome: Outcome?
    private let session: BridgeSession

    init(session: BridgeSession) {
        self.session = session
    }

    func clearOutcome() { outcome = nil }

    @discardableResult
    func send(_ action: some BridgeAction) async -> Bool {
        isBusy = true
        outcome = nil
        defer { isBusy = false }
        do {
            let reply = try await session.call { try await $0.sendControl(action) }
            outcome = .sent(warning: reply.warningText)
            return true
        } catch {
            // A rejected device token opens the login sheet instead of showing a failure.
            if (error as? BridgeError)?.requiresLogin != true { outcome = .failed(ControlRefusalText.text(for: error)) }
            return false
        }
    }
}
