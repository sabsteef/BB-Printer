import Foundation

/// Localised texts for the reasons the control actions can be refused with; other reasons use `RefusalText`.
nonisolated enum ControlRefusalText {
    static var reasons: [String: String] {
        [
            "printer_not_printing": String(localized: "Speed can only be changed during a print or pause."),
            "printer_busy": String(localized: "Moving is only possible while the printer is idle."),
            "temperature_out_of_range": String(localized: "This temperature is outside the allowed range."),
            "temperature_exceeds_loaded_material": String(localized: "Too hot for the filament loaded in this nozzle."),
            "heater_off_during_print": String(localized: "The heater cannot be switched off during a print."),
            "plate_clear_required": String(localized: "First confirm that the build plate is empty."),
            "not_homed": String(localized: "Home first: the axes are not homed."),
            "too_fast": String(localized: "Wait a moment before the next move."),
            "temp_drop_during_print": String(localized: "During a print the temperature cannot drop that far or below the filament minimum."),
            "filament_change_active": String(localized: "Filament change in progress: wait until the change is done."),
            "nozzle_cold": String(localized: "The nozzle is too cold for this filament. Wait until it is warm enough."),
            "extruder_not_active": String(localized: "Only the active nozzle can feed or retract."),
            "extruder_unknown": String(localized: "This nozzle is not reported by the printer."),
            "error_requires_stop": String(localized: "The printer reports an error that cannot be resumed. Stop the print."),
            "chamber_heater_unsupported": String(localized: "This printer does not report a chamber heater."),
            "chamber_temp_exceeds_loaded_material": String(localized: "The chamber must not be this warm with the loaded filament (PLA, TPU, PVA or BVOH)."),
        ]
    }

    static func text(for error: any Error) -> String {
        if case .preconditionFailed(let code, _) = error as? BridgeError, let text = reasons[code] { return text }
        return RefusalText.text(for: error)
    }
}
