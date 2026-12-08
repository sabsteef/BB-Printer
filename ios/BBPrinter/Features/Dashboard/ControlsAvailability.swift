import Foundation

/// Which dashboard controls are enabled. Pure, so the matrix is unit-tested.
nonisolated struct ControlsAvailability: Equatable, Sendable {
    let light: Bool
    let speed: Bool
    let pause: Bool
    let resume: Bool
    let stop: Bool

    init(deviceTrusted: Bool, printerOnline: Bool, hasPendingCommand: Bool,
         jobState: PrinterStatus.JobState, hasLightState: Bool) {
        let base = deviceTrusted && printerOnline && !hasPendingCommand
        light = base && hasLightState
        speed = base && jobState == .running
        // Pause and stop are safety actions: a command in flight never disables them.
        let safe = deviceTrusted && printerOnline
        pause = safe && jobState == .running
        resume = base && jobState == .paused
        stop = safe && jobState.isActive
    }
}
