import Foundation
import Observation

/// Active printer messages and the follow-up actions on them.
@Observable
final class AlertsModel {
    enum Phase: Equatable {
        case loading
        case loaded
        case failed(String)
    }

    enum Feedback: Equatable {
        case sent(String)
        case failed(String)
    }

    private(set) var phase: Phase = .loading
    private(set) var messages: [HMSMessage] = []
    private(set) var isBusy = false
    private(set) var feedback: Feedback?

    private let session: BridgeSession
    private let language: String

    init(session: BridgeSession, language: String = AppLanguage.code) {
        self.session = session
        self.language = language
    }

    static func sorted(_ messages: [HMSMessage]) -> [HMSMessage] {
        messages.sorted { $0.severity.rank < $1.severity.rank }
    }

    func load() async {
        do {
            let fetched = try await session.call { try await $0.problems(language: language) }
            messages = Self.sorted(fetched)
            phase = .loaded
        } catch is CancellationError {
            return
        } catch {
            // Keep what is on screen when a refresh fails; only a first load shows the error state.
            if messages.isEmpty { phase = .failed(error.localizedDescription) }
        }
    }

    func perform(_ option: HMSActionOption, on message: HMSMessage) async {
        await run(success: String(localized: "Command sent.")) { try await $0.perform(option.request(for: message)) }
    }

    func send(_ command: PrinterCommand) async {
        await run(success: String(localized: "Command sent.")) { try await $0.send(command) }
    }

    func clearFeedback() { feedback = nil }

    private func run(success: String, _ work: (BridgeClient) async throws -> Void) async {
        isBusy = true
        feedback = nil
        defer { isBusy = false }
        do {
            try await session.call(work)
            feedback = .sent(success)
        } catch {
            if (error as? BridgeError)?.requiresLogin != true { feedback = .failed(RefusalText.text(for: error)) }
        }
        // Stale buttons answer 404 and a sent action changes the list: refresh either way.
        await load()
    }
}
