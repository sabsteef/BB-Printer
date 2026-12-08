import Foundation

/// Localised text for what the bridge answers when the printer state does not allow a request.
/// Reasons come from the bridge (`precondition_failed` + `reason`); unknown ones fall back to a generic text.
nonisolated enum RefusalText {
    static var reasons: [String: String] { [
        "printer_state_unknown": String(localized: "The printer status is not known yet. Try again in a moment."),
        "printer_busy": String(localized: "The printer is busy. Wait until the print is finished."),
        "printer_offline": String(localized: "The printer is offline."),
        "state_stale": String(localized: "The printer status is out of date. Wait a moment and try again."),
        "state_incomplete": String(localized: "The bridge has not received all AMS data yet. Wait a moment and try again."),
        "no_ams_error": String(localized: "There is no active AMS error."),
        "ams_unit_unknown": String(localized: "The printer does not report this AMS."),
        "ams_slot_unknown": String(localized: "The printer does not report this slot."),
        "ams_slot_empty": String(localized: "This slot is empty."),
        "ams_tray_in_use": String(localized: "This spool is in use by the print."),
        "ams_not_drying_capable": String(localized: "This AMS cannot dry."),
        "drying_temp_exceeds_unit": String(localized: "The drying temperature is too high for this AMS."),
        "drying_temp_exceeds_loaded_material": String(localized: "The drying temperature is too high for one of the loaded materials."),
        "drying_material_mismatch": String(localized: "The chosen filament does not match the loaded materials. Choose the material that dries at the lowest temperature."),
        "loaded_material_unknown": String(localized: "A loaded spool has an unknown material, for example without RFID. Set the material of the slot or remove the spool from the AMS."),
        "unit_type_mismatch": String(localized: "The AMS type does not match what the printer reports. Try again later."),
        "dry_start_throttled": String(localized: "Drying was just started. Wait a moment before starting again."),
        "extruder_mismatch": String(localized: "This AMS feeds the other extruder."),
        "extruder_unknown": String(localized: "The bridge does not know which extruder this AMS feeds."),
        "not_loaded_from_unit": String(localized: "Nothing from this AMS is loaded in that nozzle."),
        "material_not_allowed_here": String(localized: "This material (TPU) can only be fed from the right external spool."),
        "printer_not_paused": String(localized: "The printer must be paused for this action."),
        "message_not_active": String(localized: "This message is no longer active."),
        "action_not_allowed": String(localized: "This action is not allowed for this message right now."),
        "needs_print_error": String(localized: "This action belongs to a printer error, not to this message."),
        "no_active_job": String(localized: "There is no active print."),
    ] }

    static var partial: String { String(localized: "The first step was sent to the printer, but a following step failed. Check the printer and try again.") }

    static func text(for error: any Error) -> String {
        guard let error = error as? BridgeError else { return error.localizedDescription }
        switch error {
        case .preconditionFailed(let code, _):
            return reasons[code] ?? String(localized: "The printer does not allow this right now (\(code)).")
        case .notFound:
            return String(localized: "This message is no longer active.")
        case .partialResult:
            return partial
        default:
            return error.localizedDescription
        }
    }
}
