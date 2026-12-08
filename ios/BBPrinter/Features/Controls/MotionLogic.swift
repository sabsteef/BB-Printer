import Foundation

/// What the motion sheet may do right now and why not. Pure, so the matrix is unit-tested; the bridge enforces the
/// same rules again.
nonisolated enum MotionState: Equatable, Sendable {
    case ready, needsHome, busy, filamentChange, unavailable

    init(status: PrinterStatus, access: ControlAccess) {
        if status.filamentChangeActive {
            self = .filamentChange
        } else if ![.idle, .finished, .failed].contains(status.jobState) {
            self = .busy
        } else if !access.motion {
            self = .unavailable
        } else if !status.isHomed {
            self = .needsHome
        } else {
            self = .ready
        }
    }

    /// Home only needs an idle printer; jogging also needs all axes homed.
    var homeEnabled: Bool { self == .ready || self == .needsHome }
    var jogEnabled: Bool { self == .ready }

    var pillText: String {
        switch self {
        case .ready: String(localized: "Homed · printer idle")
        case .needsHome: String(localized: "Home first")
        case .busy: String(localized: "Printer busy")
        case .filamentChange: String(localized: "Filament change in progress")
        case .unavailable: String(localized: "Not available")
        }
    }

    /// Why the pad and bed buttons are off; nil when they work.
    var reason: String? {
        switch self {
        case .ready: nil
        case .needsHome: String(localized: "Home first: tap the house in the middle. Then the toolhead can move.")
        case .busy: String(localized: "Moving is only possible while the printer is idle.")
        case .filamentChange: String(localized: "Filament change in progress: wait until the change is done.")
        case .unavailable: String(localized: "Moving is not available: log in or wait until the printer is online.")
        }
    }
}

/// Z buttons: printer Z plus moves the bed down (LIVE), so "Omlaag" is plus and "Omhoog" (bed to the nozzle) is minus.
/// Omhoog 10 mm needs the plate-is-empty confirmation (`plate_clear`); the other moves go out directly.
nonisolated struct BedMove: Hashable, Identifiable, Sendable {
    let symbol: String
    let direction: JogDirection
    let step: Double

    var id: String { "\(direction)-\(step)" }

    /// "10 mm", "0.1 mm" (locale decimal separator).
    var title: String { Measurement(value: step, unit: UnitLength.millimeters).formatted(.measurement(width: .abbreviated, usage: .asProvided)) }

    var needsConfirmation: Bool { JogAxis.z.needsPlateClear(direction, step: step) }

    static let up10 = BedMove(symbol: "chevron.up.2", direction: .minus, step: 10)
    static let up1 = BedMove(symbol: "chevron.up", direction: .minus, step: 1)
    static let up01 = BedMove(symbol: "chevron.up", direction: .minus, step: 0.1)
    static let down1 = BedMove(symbol: "chevron.down", direction: .plus, step: 1)
    static let down10 = BedMove(symbol: "chevron.down.2", direction: .plus, step: 10)

    /// Rows of the bed section: Omhoog 10 / 1 / 0,1 and Omlaag 1 / 10.
    static let upMoves = [up10, up1, up01]
    static let downMoves = [down1, down10]

    /// `plateClear` is true only after the operator confirmed an empty plate.
    func action(plateClear: Bool = false) -> ControlAction.Jog {
        ControlAction.Jog(.z, direction, step: step, plateClear: needsConfirmation && plateClear ? true : nil)
    }

    var accessibilityTitle: String { direction == .minus ? String(localized: "Up \(title)") : String(localized: "Down \(title)") }
}

nonisolated enum ExtrudeDirection: String, Sendable { case `in`, out }

nonisolated enum ExtrudeLimits {
    /// Lowest current nozzle temperature for a manual extrude; the bridge raises it per material.
    static let minTemp = 190
    static let length = 10

    /// Mirrors the bridge table (`nozzleMinPrint`); unknown material uses the global minimum.
    private static let materialMin: [String: Int] = [
        "PLA": 190, "PLA-CF": 200, "PETG": 220, "PETG-CF": 220, "PET-CF": 260, "ABS": 240, "ASA": 240,
        "PC": 260, "PA": 260, "PA-CF": 270, "PAHT-CF": 280, "PPA-CF": 280, "PPS": 290, "PPS-CF": 290,
        "TPU": 200, "PVA": 190, "BVOH": 190, "HIPS": 220, "SUPPORT": 190,
    ]

    static func minTemp(material: String?) -> Int {
        guard let material else { return minTemp }
        return max(minTemp, materialMin[material.uppercased()] ?? minTemp)
    }
}

/// Why the extruder buttons are off, or nil when they work.
nonisolated enum ExtrudeBlock: Equatable, Sendable {
    case printer(MotionState)
    case inactive(side: String)
    case cold(minimum: Int)

    var text: String {
        switch self {
        case .printer(let state): state.reason ?? ""
        case .inactive(let side):
            String(localized: "Only the active nozzle can feed or retract. Choose the \(side.lowercased()) nozzle on the printer.")
        case .cold(let minimum): String(localized: "Nozzle is too cold: at least \(minimum) °C needed.")
        }
    }

    static func evaluate(state: MotionState, extruder: PrinterStatus.Extruder?, side: String, material: String?) -> ExtrudeBlock? {
        switch state {
        case .busy, .filamentChange, .unavailable: return .printer(state)
        case .ready, .needsHome: break
        }
        guard let extruder else { return .printer(.unavailable) }
        guard extruder.isActive else { return .inactive(side: side) }
        let minimum = ExtrudeLimits.minTemp(material: material)
        return extruder.temperature.current < Double(minimum) ? .cold(minimum: minimum) : nil
    }
}

nonisolated extension PrinterStatus {
    /// Material family name of the spool loaded in an extruder, if the report tells.
    func loadedMaterial(of extruder: Extruder) -> String? {
        guard let tray = extruder.loadedTray else { return nil }
        if tray.amsID >= 254 { return ams.externalSpools.first { $0.id == tray.amsID }?.material }
        return ams.units.first { $0.id == tray.amsID }?.slots.first { $0.id == tray.slot }?.material
    }
}
