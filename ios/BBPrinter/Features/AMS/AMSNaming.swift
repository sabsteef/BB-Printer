import Foundation

/// Names and availability for the AMS screens. Pure so it is unit-tested.
nonisolated enum AMSNaming {
    static func model(typeCode: Int?) -> String? {
        switch typeCode {
        case 1: "AMS"
        case 2: "AMS lite"
        case 3: "AMS 2 Pro"
        case 4: "AMS HT"
        default: nil
        }
    }

    /// "AMS 1" for regular units (as on the dashboard card), "AMS HT" / "AMS HT 2" for the 128+ ids.
    static func title(for unit: AMSStatus.Unit, in units: [AMSStatus.Unit]) -> String {
        guard unit.id >= 128 else { return "AMS \(unit.id + 1)" }
        let hts = units.filter { $0.id >= 128 }.map(\.id).sorted()
        guard hts.count > 1, let index = hts.firstIndex(of: unit.id) else { return "AMS HT" }
        return "AMS HT \(index + 1)"
    }
}

/// Which AMS actions are enabled. The bridge re-checks every one; this only avoids pointless taps.
nonisolated struct AMSAvailability: Equatable, Sendable {
    let filament: Bool
    let dryStart: Bool
    let dryStop: Bool
    /// Setting a spool without chip; the bridge refuses the spool the print is using.
    let slotSet: Bool

    init(deviceTrusted: Bool, printerOnline: Bool, isBusy: Bool, jobState: PrinterStatus.JobState) {
        let base = deviceTrusted && printerOnline && !isBusy
        // A paused print may wait on a filament change; the bridge decides whether the error allows it.
        filament = base && (!jobState.isActive || jobState == .paused)
        dryStart = base && !jobState.isActive
        // Stopping a dryer is a safety action on the bridge: never gated on the print state.
        dryStop = base
        slotSet = base
    }
}
