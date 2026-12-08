import Foundation
import Observation

@Observable
final class DashboardModel {
    enum Connection: Equatable {
        case connecting
        case live
        case offline(String)
    }

    private(set) var status: PrinterStatus?
    private(set) var printerOnline = false
    private(set) var connection: Connection = .connecting
    private(set) var pendingCommand: PrinterCommand?
    private(set) var problems: [HMSMessage] = []
    var commandError: String?

    let session: BridgeSession
    var client: BridgeClient { session.client }
    private var problemSignature = "0-0-false"
    private var problemTask: Task<Void, Never>?
    private let language = AppLanguage.code

    init(session: BridgeSession) {
        self.session = session
    }

    /// Keeps the live stream open for as long as the calling task (the view's `.task`) lives.
    func run() async {
        var delay: Duration = .seconds(1)
        while !Task.isCancelled {
            connection = .connecting
            do {
                try await session.refresh()
                for try await snapshot in client.events() {
                    apply(snapshot)
                    delay = .seconds(1)
                }
                connection = .offline(String(localized: "Connection to the bridge was lost."))
            } catch is CancellationError {
                return
            } catch {
                connection = .offline(error.localizedDescription)
            }
            try? await Task.sleep(for: delay)
            delay = min(delay * 2, .seconds(30))
        }
    }

    func send(_ command: PrinterCommand) async {
        pendingCommand = command
        defer { pendingCommand = nil }
        do {
            try await session.call { try await $0.send(command) }
        } catch {
            // A rejected device token opens the login sheet instead of an alert.
            if (error as? BridgeError)?.requiresLogin != true { commandError = error.localizedDescription }
        }
    }

    #if DEBUG
    /// Sample data for the render tests (the properties are otherwise only set by the live stream).
    func seedForRender(state: JSONValue, online: Bool = true) {
        apply(Snapshot(connected: online, state: state))
    }
    #endif

    private func apply(_ snapshot: Snapshot) {
        connection = .live
        printerOnline = snapshot.connected
        let status = PrinterStatus(state: snapshot.state)
        self.status = status
        if status.problemSignature != problemSignature {
            problemSignature = status.problemSignature
            refreshProblems(expected: status.errorCount)
        }
    }

    /// Texts only change when the set of codes changes, so they are fetched on change, not per report.
    private func refreshProblems(expected count: Int) {
        problemTask?.cancel()
        guard count > 0 else {
            problems = []
            return
        }
        problemTask = Task {
            guard let messages = try? await client.problems(language: language), !Task.isCancelled else { return }
            problems = messages
        }
    }
}
