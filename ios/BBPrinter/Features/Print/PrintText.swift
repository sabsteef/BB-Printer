import Foundation

/// Localised texts for print start refusals. Keys are the bridge's `reason` (or `code` when there is no reason).
nonisolated enum PrintText {
    static var startDisabled: String { String(localized: "Starting prints is switched off on the bridge.") }
    static var loginNeeded: String { String(localized: "Log in to print.") }
    static var offline: String { String(localized: "No connection to the bridge. Check your network and try again.") }
    static var outcomeUnknown: String { String(localized: "No answer from the bridge. Whether the print started is not known yet. Check the printer. Retrying never starts a second print.") }
    static var tokenExpired: String { String(localized: "The confirmation expired. Check the details and confirm again that the build plate is empty.") }

    static var reasons: [String: String] { [
        "bed_not_confirmed": String(localized: "Confirm first that the build plate is empty."),
        "printer_offline": String(localized: "The printer is offline."),
        "not_configured": String(localized: "No printer is set up on the bridge yet."),
        "printer_unavailable": String(localized: "The printer did not accept the job. Check the printer and try again."),
        "not_connected": String(localized: "The bridge has no connection to the printer."),
        "state_stale": String(localized: "The printer status is out of date. Wait a moment and try again."),
        "state_incomplete": String(localized: "The printer status is not complete yet. Wait a moment and try again."),
        "printer_state_unknown": String(localized: "The printer status is not known yet. Wait a moment and try again."),
        "printer_busy": String(localized: "The printer is busy."),
        "print_error_active": String(localized: "The printer reports an error. Resolve it first."),
        "hms_error_active": String(localized: "A serious printer alert is active. Resolve it first."),
        "start_pending": String(localized: "A print was just started. Wait until the printer confirms it."),
        "not_sliced": String(localized: "This file is not sliced."),
        "wrong_printer_model": String(localized: "This file was sliced for a different printer model."),
        "nozzle_mismatch": String(localized: "The nozzle in the printer does not match the nozzle in the file."),
        "bed_type_mismatch": String(localized: "The chosen build plate differs from the plate the file was sliced for. Confirm that you want to continue anyway."),
        "nozzle_unverified": String(localized: "The bridge cannot check the nozzle diameter. Confirm at the bottom that you want to continue anyway."),
        "tray_empty": String(localized: "A chosen spool is empty."),
        "tray_wrong_extruder": String(localized: "A chosen spool belongs to a different extruder than the filament needs."),
        "tray_extruder_unknown": String(localized: "The extruder of a chosen AMS is unknown. Choose another spool."),
        "tpu_not_allowed": String(localized: "TPU can only be printed from the right external spool."),
        "material_mismatch": String(localized: "The material of a chosen spool differs from the filament in the file."),
        "material_band_mismatch": String(localized: "The materials have print temperatures that are too different. This cannot be overridden."),
        "ams_ht_unsupported": String(localized: "Printing from an AMS HT is not supported yet."),
        "confirm_token_invalid": tokenExpired,
        "print_start_disabled": startDisabled,
        "mapping_required": String(localized: "Assign every filament to a spool."),
        "mapping_incomplete": String(localized: "Not every filament is assigned to a spool."),
        "unknown_filament": String(localized: "The assignment names a filament that is not in this file."),
        "duplicate_filament": String(localized: "A filament was assigned twice."),
        "missing_filament": String(localized: "Not every filament is assigned to a spool."),
        "duplicate_tray": String(localized: "The same spool was chosen for two filaments."),
        "extruder_unknown": String(localized: "The file does not say which extruder a filament uses. Slice it again."),
        "too_many_filaments": String(localized: "There are too many filaments for one print."),
        "idempotency_key_conflict": String(localized: "Wait a moment, the previous request is still running."),
        "too_many_keys": String(localized: "Too many recent print requests. Wait a moment."),
    ] }

    /// Message for a failed print request, or `nil` when nothing should be shown (cancelled).
    static func message(for error: any Error) -> String? {
        if error is CancellationError { return nil }
        if let urlError = error as? URLError {
            return urlError.code == .cancelled ? nil : offline
        }
        if let failure = error as? PrintFailure { return failureMessage(failure) }
        guard let bridge = error as? BridgeError else { return error.localizedDescription }
        if bridge.requiresLogin { return loginNeeded }
        if case .server(let status, _) = bridge { return String(localized: "Bridge error \(status).") }
        return bridge.errorDescription
    }

    static func failureMessage(_ failure: PrintFailure) -> String {
        if failure.isStartDisabled { return startDisabled }
        if let text = reasons[failure.key] ?? failure.code.flatMap({ reasons[$0] }) { return text }
        switch failure.status {
        case 404: return String(localized: "The file or the plate is no longer on the printer.")
        case 429:
            guard let wait = failure.retryAfter else { return String(localized: "Please wait: a print was just requested.") }
            return String(localized: "Please wait: a print was just requested. Try again in \(wait) seconds.")
        case 503: return String(localized: "The bridge is still reading the file from the printer. Try again shortly.")
        case 502: return reasons["printer_unavailable"] ?? ""
        case 400: return String(localized: "The bridge does not accept this print request.")
        case 403: return String(localized: "The bridge does not allow control right now.")
        default: return String(localized: "Bridge error \(failure.status).")
        }
    }

    static func warning(_ warning: PrintWarning) -> String {
        switch warning.code {
        case "color_mismatch": String(localized: "The colour of the spool differs from the file.")
        case "material_mismatch": String(localized: "The material of the spool differs from the file.")
        case "bed_type_mismatch": String(localized: "The chosen build plate differs from the file.")
        case "nozzle_unverified": String(localized: "The nozzle diameter could not be checked.")
        case "no_match": String(localized: "No matching spool found.")
        default: String(localized: "Warning from the bridge: \(warning.code).")
        }
    }
}
