import Foundation

/// Names for the bridge's option keys and calibration kinds. Unknown keys are not shown.
nonisolated enum PrinterOptionText {
    struct Entry: Equatable { let title: String; let detail: String }

    static func entry(for key: String) -> Entry? {
        switch key {
        case "auto_recovery":
            Entry(title: String(localized: "Auto recovery"), detail: String(localized: "The printer recovers by itself after a missed step."))
        case "auto_switch_filament":
            Entry(title: String(localized: "Auto-switch filament"), detail: String(localized: "Switches to an identical spool when a spool runs empty."))
        case "sound_enable":
            Entry(title: String(localized: "Sounds"), detail: String(localized: "Notification sounds from the printer."))
        case "filament_tangle_detect":
            Entry(title: String(localized: "Filament tangle detection"), detail: String(localized: "Stops the print when the filament jams."))
        case "nozzle_blob_detect":
            Entry(title: String(localized: "Nozzle clumping detection"), detail: String(localized: "Warns about filament residue on the nozzle."))
        case "first_layer_inspector":
            Entry(title: String(localized: "First layer check"), detail: String(localized: "Uses the camera to check that the first layer is laid down well."))
        case "buildplate_marker_detector":
            Entry(title: String(localized: "Build plate detection"),
                  detail: String(localized: "The camera checks the type and position of the build plate and pauses the print when it does not match the plate the file was sliced for."))
        default: nil
        }
    }

    /// Options shown under "AI detections"; every other known key goes under "General".
    static let detectionKeys: [String] = ["filament_tangle_detect", "nozzle_blob_detect", "first_layer_inspector", "buildplate_marker_detector"]

    /// Rough duration in minutes, shown next to the step name.
    static func calibrationMinutes(_ kind: String) -> Int? {
        switch kind {
        case "bed_leveling": 23
        case "vibration": 4
        default: nil
        }
    }

    static func calibrationTitle(_ kind: String) -> String? {
        switch kind {
        case "bed_leveling": String(localized: "Bed leveling")
        case "vibration": String(localized: "Vibration compensation")
        case "motor_noise": String(localized: "Motor noise cancellation")
        case "nozzle_offset": String(localized: "Nozzle offset")
        case "high_temp_bed_leveling": String(localized: "High-temperature bed leveling")
        default: nil
        }
    }

    static func calibrationDetail(_ kind: String) -> String {
        switch kind {
        case "bed_leveling": String(localized: "The printer measures the bed. Takes a few minutes.")
        case "vibration": String(localized: "The printer measures resonance and adjusts its movements. Makes noise.")
        case "motor_noise": String(localized: "The printer measures its motors to make them quieter. Makes noise.")
        case "nozzle_offset": String(localized: "The printer measures the offset between the left and right nozzle.")
        case "high_temp_bed_leveling": String(localized: "The printer heats the bed and measures it hot. Takes longer than normal leveling.")
        default: ""
        }
    }
}

/// Whether a calibration may start: only an idle, online printer and a trusted device.
nonisolated enum CalibrationAvailability {
    static func canStart(jobState: PrinterStatus.JobState?, printerOnline: Bool, deviceTrusted: Bool) -> Bool {
        guard printerOnline, deviceTrusted, let jobState else { return false }
        switch jobState {
        case .idle, .finished, .failed: return true
        default: return false
        }
    }

    /// Start needs a chosen kind, the explicit "plate is empty" statement and an idle printer.
    static func canConfirm(selected: String?, plateClear: Bool, available: Bool) -> Bool {
        selected != nil && plateClear && available
    }

    static func reasonUnavailable(jobState: PrinterStatus.JobState?, printerOnline: Bool) -> String? {
        guard printerOnline, let jobState else { return String(localized: "The printer is offline.") }
        switch jobState {
        case .idle, .finished, .failed: return nil
        default: return String(localized: "Calibration is only possible when the printer is idle.")
        }
    }
}
