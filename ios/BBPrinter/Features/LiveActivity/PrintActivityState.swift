import Foundation

/// Maps the live printer report to the Live Activity content state, and decides what to do with it.
nonisolated extension PrintActivityAttributes.ContentState {
    /// Nil when there is nothing to show (idle printer, unknown state).
    init?(status: PrinterStatus, problems: [HMSMessage] = [], now: Date = .now) {
        let phase: Phase
        switch status.jobState {
        case .running: phase = status.printError == nil ? .printing : .error
        case .paused: phase = .paused
        case .preparing: phase = .preparing
        case .finished: phase = .finished
        case .failed: phase = .failed
        case .idle, .other: return nil
        }
        let remaining = max(0, status.remainingMinutes ?? 0)
        let finished = phase == .finished
        self.init(state: phase,
                  progress: finished ? 100 : min(100, max(0, status.percent ?? 0)),
                  remainingMinutes: finished ? 0 : remaining,
                  layer: status.layer ?? 0,
                  totalLayers: status.totalLayers ?? 0,
                  endsAt: now.addingTimeInterval(Double(remaining) * 60).timeIntervalSince1970,
                  stage: nil,
                  activeNozzle: Self.nozzle(status),
                  hmsSeverity: Self.level(status, problems: problems))
    }

    /// Extruder id 0 is the right nozzle, 1 the left one; single-nozzle printers show none.
    private static func nozzle(_ status: PrinterStatus) -> Nozzle? {
        guard status.extruders.count > 1, let active = status.extruders.first(where: \.isActive) else { return nil }
        return active.id == 0 ? .right : .left
    }

    private static func level(_ status: PrinterStatus, problems: [HMSMessage]) -> HMSLevel {
        if problems.contains(where: { $0.severity == .fatal || $0.severity == .serious }) { return .error }
        if !problems.isEmpty || status.printError != nil { return .warning }
        return .none
    }
}

/// What the controller should do for one new content state.
nonisolated enum LiveActivityAction: Equatable, Sendable {
    case none
    case start(PrintActivityAttributes.ContentState)
    case update(PrintActivityAttributes.ContentState)
    /// Final state shown on the lock screen for a while, then dismissed.
    case end(PrintActivityAttributes.ContentState)
    case endNow

    /// - Parameters:
    ///   - next: state from the latest snapshot; nil when the printer is idle.
    ///   - current: the content state the running activity last got; nil when none runs.
    ///   - isAppActive: ActivityKit only lets the foreground app start an activity.
    static func decide(next: PrintActivityAttributes.ContentState?,
                       current: PrintActivityAttributes.ContentState?,
                       hasActivity: Bool, isAppActive: Bool) -> LiveActivityAction {
        guard let next else { return hasActivity ? .endNow : .none }
        if next.state.isTerminal { return hasActivity ? .end(next) : .none }
        guard hasActivity else { return isAppActive ? .start(next) : .none }
        if let current, !next.differsMeaningfully(from: current) { return .none }
        return .update(next)
    }
}
