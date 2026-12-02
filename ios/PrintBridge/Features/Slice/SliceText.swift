import Foundation

/// What to tell the user about a failed slice, and what they can do about it.
nonisolated struct SliceAdvice: Equatable, Sendable {
    enum Action: Equatable, Sendable {
        /// Same request again (busy, unavailable, timeout).
        case retry
        /// Change the setup (other spool, quality, plate) and slice again.
        case changeSetup
        /// Nothing the user can do in the app.
        case none
    }

    let text: String
    let action: Action
}

nonisolated enum SliceText {
    /// "Colour 1: right nozzle (AMS B or external right)"; "Colour 1: nozzle unknown" when the slicer did not say.
    static func needLine(_ need: SliceRules.SideNeed) -> String {
        guard need.extruder == 0 || need.extruder == 1 else {
            return String(localized: "Colour \(need.index): nozzle unknown")
        }
        let sources = need.sources.formatted(.list(type: .or, width: .standard))
        return need.extruder == 0 ? String(localized: "Colour \(need.index): right nozzle (\(sources))")
                                  : String(localized: "Colour \(need.index): left nozzle (\(sources))")
    }

    /// The warning under a need line, nil when the chosen spool already fits.
    static func needProblem(_ need: SliceRules.SideNeed) -> String? {
        switch need.problem {
        case .chosenOnOtherSide(let label)?:
            String(localized: "Spool \(label) chosen for colour \(need.index) feeds the other nozzle. Load a spool on the needed side and pick it in the print step.")
        case .noLoadedSpool?:
            String(localized: "No loaded spool feeds this nozzle. Load one before printing.")
        case nil:
            nil
        }
    }

    /// Maps the slicer's error codes (and the transport errors around them) to plain text.
    static func advice(forCode code: String) -> SliceAdvice {
        switch code {
        case "slicer_busy":
            SliceAdvice(text: String(localized: "The slicer is busy with another job. Try again in a minute."), action: .retry)
        case "slicer_unavailable":
            SliceAdvice(text: String(localized: "The slicer on your NAS is not responding. Check that its container is running."), action: .retry)
        case "bridge_restarted":
            SliceAdvice(text: String(localized: "The bridge restarted while slicing. Start again."), action: .retry)
        case "slice_timeout":
            SliceAdvice(text: String(localized: "Slicing took too long and was stopped. Try a lower quality or fewer parts."), action: .changeSetup)
        case "engine_crash", "slice_failed":
            SliceAdvice(text: String(localized: "The slicer could not slice this model. Try another quality or plate."), action: .changeSetup)
        case "preset_incompatible", "unknown_preset":
            SliceAdvice(text: String(localized: "A chosen filament or quality does not work with this printer setup. Choose other presets."), action: .changeSetup)
        case "bed_filament_mismatch":
            SliceAdvice(text: String(localized: "This filament does not suit the chosen build plate. Choose another plate or filament."), action: .changeSetup)
        case "unprintable_area":
            SliceAdvice(text: String(localized: "The model does not fit on the build plate, or part of it is outside the printable area."), action: .changeSetup)
        case "too_many_colours":
            SliceAdvice(text: String(localized: "Slicing supports one or two colours for now. This plate has more."), action: .changeSetup)
        case "unsupported_colour_layout":
            SliceAdvice(text: String(localized: "The colours of this model are laid out in a way the slicer cannot handle yet."), action: .none)
        case "disk_full":
            SliceAdvice(text: String(localized: "The NAS has no room left for slicing. Free up space and try again."), action: .retry)
        case "output_too_large":
            SliceAdvice(text: String(localized: "The sliced file is too large for the printer. Try a lower quality or fewer parts."), action: .changeSetup)
        case "validation_failed", "output_invalid":
            SliceAdvice(text: String(localized: "The sliced file did not pass the safety checks, so it was not sent to the printer."), action: .changeSetup)
        case "input_invalid", "invalid_input", "unsupported_input":
            SliceAdvice(text: String(localized: "This file cannot be sliced. Choose a valid STL or 3MF file."), action: .none)
        case "source_unavailable":
            SliceAdvice(text: String(localized: "The model could not be downloaded from MakerWorld. Try again later."), action: .retry)
        case "canceled":
            SliceAdvice(text: String(localized: "Slicing was cancelled."), action: .changeSetup)
        default:
            SliceAdvice(text: String(localized: "Slicing failed (\(code))."), action: .retry)
        }
    }

    /// For anything thrown while creating, polling or cancelling.
    static func advice(for error: any Error) -> SliceAdvice {
        if let failure = error as? SliceFailure {
            if failure.code == "upload_failed", failure.message == "no storage inserted in the printer" {
                return SliceAdvice(text: String(localized: "There is no SD card or USB stick in the printer. Insert one and slice again."),
                                   action: .retry)
            }
            if ["invalid_request", "upload_failed"].contains(failure.code), let message = failure.message, !message.isEmpty {
                return SliceAdvice(text: message, action: failure.code == "invalid_request" ? .changeSetup : .retry)
            }
            if failure.code == "validation_failed", let message = failure.message, !message.isEmpty {
                let base = advice(forCode: failure.code)
                return SliceAdvice(text: base.text + "\n" + message, action: base.action)
            }
            return advice(forCode: failure.code)
        }
        switch error as? BridgeError {
        case .tooManyRequests?:
            return SliceAdvice(text: String(localized: "Please wait a moment: slicing can be started 6 times a minute."), action: .retry)
        case .notFound?:
            return advice(forCode: "bridge_restarted")
        case .tooLarge?:
            return SliceAdvice(text: String(localized: "The file is too large to slice."), action: .none)
        case .some(let bridge):
            return SliceAdvice(text: bridge.errorDescription ?? String(localized: "Slicing failed."), action: .retry)
        case nil:
            if error is URLError {
                return SliceAdvice(text: String(localized: "No connection to the bridge. Check your network and try again."), action: .retry)
            }
            return SliceAdvice(text: (error as? LocalizedError)?.errorDescription ?? String(localized: "Slicing failed."), action: .retry)
        }
    }

    static func message(for error: any Error) -> String { advice(for: error).text }

    /// Stage names for the progress list and VoiceOver.
    static func title(_ state: SliceState) -> String {
        switch state {
        case .queued: String(localized: "Waiting in line")
        case .fetching: String(localized: "Fetching the model")
        case .preparing: String(localized: "Preparing the geometry")
        case .slicing: String(localized: "Slicing")
        case .validating: String(localized: "Checking the result")
        case .uploading: String(localized: "Sending to the printer")
        case .done: String(localized: "Ready to print")
        case .failed: String(localized: "Slicing failed")
        case .canceled: String(localized: "Slicing cancelled")
        case .unknown: String(localized: "Working")
        }
    }

    static func elapsed(_ seconds: Int) -> String {
        let total = max(0, seconds)
        return "\(total / 60):\(String(format: "%02d", total % 60))"
    }
}
