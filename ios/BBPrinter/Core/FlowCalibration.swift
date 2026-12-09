import Foundation

/// One flow dynamics (pressure advance) calibration the printer keeps, from the bridge's `pa_cali` table.
nonisolated struct FlowCalibration: Equatable, Sendable {
    let index: Int
    let name: String
    let k: Double?
    let filamentID: String?
    /// 0 right (main), 1 left; nil when not reported.
    let extruder: Int?
    let nozzleDiameter: Double?

    /// The table under the state's top-level `pa_cali` key; empty until the bridge received it.
    static func table(_ state: JSONValue?) -> [FlowCalibration] {
        (state?["pa_cali"]?["filaments"]?.array ?? []).compactMap { row in
            guard let index = row["cali_idx"]?.int else { return nil }
            return FlowCalibration(index: index, name: row["name"]?.string ?? "", k: row["k_value"]?.number,
                                   filamentID: row["filament_id"]?.string.flatMap { $0.isEmpty ? nil : $0 },
                                   extruder: row["extruder_id"]?.int, nozzleDiameter: row["nozzle_diameter"]?.number)
        }
    }
}

/// What the printer uses for a spool.
nonisolated enum SpoolCalibration: Equatable, Sendable {
    /// The spool has no calibration chosen: the printer uses the filament's default K.
    case none
    case found(FlowCalibration)
    /// The chosen index belongs to a calibration of another filament (seen live after changing spools); Bambu Studio
    /// then shows the default for the spool.
    case otherFilament(FlowCalibration)
    /// A calibration is chosen but the table does not (yet) name it.
    case unknown(index: Int)

    /// The table row with the spool's `cali_idx` (Bambu Studio find_by_cali_idx); its filament must be the spool's, and
    /// extruder and nozzle size narrow it down when the printer repeats an index.
    static func of(_ spool: AMSStatus.Spool, extruder: Int?, nozzleDiameter: Double?, table: [FlowCalibration]) -> SpoolCalibration? {
        guard spool.material != nil, let index = spool.caliIdx else { return nil }
        guard index >= 0 else { return SpoolCalibration.none }
        var rows = table.filter { $0.index == index && ($0.filamentID == nil || $0.filamentID == spool.trayInfoIdx) }
        if let extruder, rows.contains(where: { $0.extruder == extruder }) { rows = rows.filter { $0.extruder == extruder } }
        if let nozzleDiameter, rows.contains(where: { $0.nozzleDiameter.map { abs($0 - nozzleDiameter) < 0.01 } ?? false }) {
            rows = rows.filter { $0.nozzleDiameter.map { abs($0 - nozzleDiameter) < 0.01 } ?? false }
        }
        if let row = rows.first { return .found(row) }
        if let other = table.first(where: { $0.index == index }) { return .otherFilament(other) }
        return .unknown(index: index)
    }

    /// "Flow calibration: PETG Matte wit · K 0.024".
    var text: String {
        switch self {
        case .none: String(localized: "No flow calibration chosen, the printer uses the default")
        case .found(let cal):
            [cal.name.isEmpty ? String(localized: "Flow calibration \(cal.index)") : String(localized: "Flow calibration: \(cal.name)"),
             cal.k.map { "K \($0.formatted(.number.precision(.fractionLength(3))))" }].compactMap { $0 }.joined(separator: " · ")
        case .otherFilament(let cal):
            String(localized: "Flow calibration \(cal.name.isEmpty ? String(cal.index) : cal.name) is for another filament")
        case .unknown(let index): String(localized: "Flow calibration \(index)")
        }
    }
}
