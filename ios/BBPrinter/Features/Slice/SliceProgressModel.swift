import Foundation
import Observation
import UIKit

/// Follows one slice job on the bridge until it is done, failed or cancelled.
@Observable
final class SliceProgressModel {
    enum Phase: Equatable {
        case running(SliceState)
        /// Sliced and uploaded to the printer storage.
        case done(PrinterFile)
        case failed(SliceAdvice)
        case canceled
    }

    /// Longer than the slicer's own 15 minute limit, so a silent stop still ends here.
    static let maxPolls = 20 * 60
    /// Poll failures in a row before the screen gives up (a flaky mobile network is normal).
    static let maxConsecutiveFailures = 5

    let sliceID: String
    let title: String
    private let gateway: any SliceGateway
    private let pollInterval: Duration
    private let sleep: @Sendable (Duration) async throws -> Void
    private let announce: @MainActor (String) -> Void
    private let choices: [(index: Int, tray: TrayKey?)]
    private let trays: [PrintTray]
    private let onDone: @MainActor () -> Void

    private(set) var phase: Phase = .running(.queued)
    private(set) var elapsedSeconds = 0
    private(set) var engine: String?
    private(set) var isCancelling = false
    /// Which nozzle each used filament needs, set when the job is done.
    private(set) var needs: [SliceRules.SideNeed] = []

    init(sliceID: String, title: String, gateway: any SliceGateway, pollInterval: Duration = .seconds(1),
         sleep: @escaping @Sendable (Duration) async throws -> Void = { try await Task.sleep(for: $0) },
         announce: @escaping @MainActor (String) -> Void = { UIAccessibility.post(notification: .announcement, argument: $0) },
         choices: [(index: Int, tray: TrayKey?)] = [], trays: [PrintTray] = [], onDone: @escaping @MainActor () -> Void = {}) {
        self.choices = choices
        self.trays = trays
        self.onDone = onDone
        self.sliceID = sliceID
        self.title = title
        self.gateway = gateway
        self.pollInterval = pollInterval
        self.sleep = sleep
        self.announce = announce
    }

    var isFinished: Bool {
        if case .running = phase { false } else { true }
    }

    /// Where each step of the list stands.
    enum StepStatus: Equatable { case pending, current, complete }

    func status(of step: SliceState) -> StepStatus {
        let order = SliceState.steps
        guard let stepPosition = order.firstIndex(of: step) else { return .pending }
        switch phase {
        case .done: return .complete
        case .failed, .canceled: return .pending
        case .running(let state):
            guard let current = order.firstIndex(of: state) else { return .pending }
            if stepPosition < current { return .complete }
            return stepPosition == current ? .current : .pending
        }
    }

    /// Polls until the job ends. Cancelling the task only stops the polling; use `cancel()` to stop the job.
    func run() async {
        var failures = 0
        for _ in 0..<Self.maxPolls {
            if isFinished { return }
            do {
                let status = try await gateway.call { [sliceID] in try await $0.sliceStatus(id: sliceID) }
                failures = 0
                apply(status)
                if isFinished { return }
            } catch is CancellationError {
                return
            } catch {
                if (error as? BridgeError)?.requiresLogin == true { gateway.requestLogin() }
                failures += 1
                let fatal = error is SliceFailure || (error as? BridgeError) == .notFound
                if fatal || failures >= Self.maxConsecutiveFailures {
                    conclude(.failed(SliceText.advice(for: error)))
                    return
                }
            }
            do { try await sleep(pollInterval) } catch { return }
        }
        conclude(.failed(SliceText.advice(forCode: "slice_timeout")))
    }

    /// Asks the bridge to stop the job; the next poll reports `canceled`.
    func cancel() async {
        guard !isFinished, !isCancelling else { return }
        isCancelling = true
        defer { isCancelling = false }
        do {
            try await gateway.call { [sliceID] in try await $0.cancelSlice(id: sliceID) }
            conclude(.canceled)
        } catch {
            // The job may have ended on its own meanwhile: the next poll says so.
            if (error as? BridgeError)?.requiresLogin == true { gateway.requestLogin() }
        }
    }

    func apply(_ status: SliceStatus) {
        guard !isFinished else { return }
        elapsedSeconds = max(elapsedSeconds, status.elapsedSeconds)
        engine = status.engine ?? engine
        switch status.state {
        case .done:
            guard let result = status.result, !result.name.isEmpty else {
                conclude(.failed(SliceText.advice(forCode: "validation_failed")))
                return
            }
            needs = SliceRules.sideNeeds(extruders: result.extruders, choices: choices, trays: trays)
            conclude(.done(PrinterFile(name: result.name, size: result.size, modified: nil, kind: .threeMF, printable: true,
                                        storage: result.storage)))
        case .failed:
            conclude(.failed(SliceText.advice(for: SliceFailure(code: status.error?.code ?? "slice_failed",
                                                              message: status.error?.message))))
        case .canceled:
            conclude(.canceled)
        default:
            let next = Phase.running(status.state)
            if next != phase {
                phase = next
                announce(SliceText.title(status.state))
            }
        }
    }

    private func conclude(_ next: Phase) {
        guard !isFinished else { return }
        phase = next
        switch next {
        case .done:
            announce(SliceText.title(.done))
            onDone()
        case .failed(let advice): announce(advice.text)
        case .canceled: announce(SliceText.title(.canceled))
        case .running: break
        }
    }
}
