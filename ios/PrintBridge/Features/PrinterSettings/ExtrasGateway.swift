import Foundation

/// How the printer-extras models reach the bridge: the session builds a fresh client per call and routes
/// "log in again" errors; tests substitute a fake.
protocol ExtrasGateway {
    var canControl: Bool { get }
    func requestLogin()
    func call<T>(_ work: (any ExtrasAPI) async throws -> T) async throws -> T
}

struct SessionExtrasGateway: ExtrasGateway {
    let session: BridgeSession

    var canControl: Bool { session.isTrusted }
    func requestLogin() { session.requestLogin() }

    func call<T>(_ work: (any ExtrasAPI) async throws -> T) async throws -> T {
        try await session.call { client in try await work(client) }
    }
}

/// User-facing text for failed extras requests, pure so it can be tested.
nonisolated enum ExtrasText {
    /// `nil` when nothing should be shown (cancelled, or a login prompt opens).
    static func message(for error: any Error) -> String? {
        if case .preconditionFailed(let code, _)? = error as? BridgeError, let text = reason(code) { return text }
        return FilesText.message(for: error)
    }

    static func reason(_ code: String) -> String? {
        switch code {
        case "printer_busy": String(localized: "The printer is busy. Try again when it is idle.")
        case "print_error_active": String(localized: "The printer still shows an error. Resolve it first.")
        case "hms_error_active": String(localized: "A printer alert is open. Resolve it first.")
        case "printer_not_printing": String(localized: "The printer is not printing.")
        case "printer_offline": String(localized: "The printer is offline.")
        case "state_stale", "printer_state_unknown": String(localized: "The printer status is not up to date yet. Try again in a moment.")
        case "confirmation_required": String(localized: "Confirm the calibration first.")
        case "plate_clear_required": String(localized: "First confirm that the build plate is empty.")
        case "calibration_disabled": String(localized: "Calibration is turned off on the bridge.")
        case "would_skip_all": String(localized: "You cannot skip every object. Stop the print instead.")
        case "job_file_ambiguous": String(localized: "The file of this print exists on both USB and internal storage, so the objects cannot be listed.")
        case "option_unsupported": String(localized: "This printer does not offer this option.")
        case "resolution_unsupported": String(localized: "The printer does not offer this resolution.")
        case "camera_unsupported": String(localized: "The printer does not offer this camera.")
        case "filament_change_active": String(localized: "A filament change is in progress. Wait until it is done.")
        default: nil
        }
    }
}
