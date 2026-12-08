import Foundation

/// Drying limits, mirrored from the bridge (`commands_ams.go`, `ams_check.go`) so the sheet only offers
/// values the bridge accepts. The bridge stays the authority and re-checks everything.
nonisolated struct DryingLimits: Equatable, Sendable {
    static let minTemp = 45
    static let tempStep = 5
    static let hours = 1...72
    static let defaultHours = 8
    /// AMS 2 Pro (type 3) and AMS HT (type 4).
    static let unitMax = [3: 65, 4: 85]
    static let materialMax: [String: Int] = [
        "PLA": 55, "PLA-CF": 55, "PVA": 55, "BVOH": 55, "SUPPORT": 55,
        "PETG": 65, "PETG-CF": 65, "TPU": 65, "HIPS": 65,
        "ABS": 80, "ASA": 80,
        "PC": 85, "PA": 85, "PA-CF": 85, "PAHT-CF": 85, "PPA-CF": 85, "PPS": 85, "PPS-CF": 85, "PET-CF": 85,
    ]
    static let filaments = materialMax.keys.sorted()

    enum Issue: Equatable, Sendable {
        case notDryingCapable
        case loadedMaterialUnknown
        case stateIncomplete
        case materialMismatch(loaded: String)
        case tempTooHigh(max: Int)
    }

    let unit: AMSStatus.Unit

    /// Base family of a printer material name: "PLA Matte" -> "PLA".
    static func family(_ material: String) -> String {
        material.split(separator: " ").first.map { $0.uppercased() } ?? ""
    }

    var unitCap: Int? { unit.typeCode.flatMap { Self.unitMax[$0] } }
    var isDryingCapable: Bool { unitCap != nil }

    /// Lowest cap among loaded materials; nil for an empty unit. `.unknown` when one is outside the table.
    private enum Loaded { case empty, cap(Int, material: String), unknown, incomplete }

    private static let emptyTrayState = 10
    private static let trayCount = [3: 4, 4: 1]

    /// Mirrors the bridge: a short tray list is incomplete; a spool without a known type (no RFID) or a
    /// slot with no presence signal cannot be judged.
    private var loaded: Loaded {
        if let expected = unit.typeCode.flatMap({ Self.trayCount[$0] }), unit.slots.count < expected { return .incomplete }
        var lowest: (cap: Int, material: String)?
        for slot in unit.slots {
            guard let material = slot.material else {
                guard let state = slot.state else { return .incomplete }
                if state != Self.emptyTrayState { return .unknown }
                continue
            }
            let family = Self.family(material)
            guard let cap = Self.materialMax[family] else { return .unknown }
            if let current = lowest, current.cap <= cap { continue }
            lowest = (cap, family)
        }
        guard let lowest else { return .empty }
        return .cap(lowest.cap, material: lowest.material)
    }

    /// The filament to preselect: the loaded one that dries coolest (it decides what is safe), else PLA.
    var suggestedFilament: String {
        if case .cap(_, let material) = loaded { return material }
        return "PLA"
    }

    /// Highest temperature accepted for `filament` in this unit; nil when the unit cannot dry.
    func maxTemp(for filament: String) -> Int? {
        guard let unitCap, let material = Self.materialMax[filament] else { return nil }
        var cap = min(unitCap, material)
        if case .cap(let loadedCap, _) = loaded { cap = min(cap, loadedCap) }
        return cap
    }

    func issue(filament: String, temp: Int) -> Issue? {
        guard isDryingCapable, let requested = Self.materialMax[filament] else { return .notDryingCapable }
        switch loaded {
        case .unknown: return .loadedMaterialUnknown
        case .incomplete: return .stateIncomplete
        case .cap(let cap, let material) where cap < requested: return .materialMismatch(loaded: material)
        default: break
        }
        guard let max = maxTemp(for: filament) else { return .notDryingCapable }
        return temp > max ? .tempTooHigh(max: max) : nil
    }

    func defaultTemp(for filament: String) -> Int {
        max(Self.minTemp, maxTemp(for: filament) ?? Self.minTemp)
    }
}

extension DryingLimits.Issue {
    var text: String {
        switch self {
        case .notDryingCapable: String(localized: "This AMS cannot dry.")
        case .loadedMaterialUnknown: RefusalText.reasons["loaded_material_unknown"] ?? ""
        case .stateIncomplete: RefusalText.reasons["state_incomplete"] ?? ""
        case .materialMismatch(let loaded): String(localized: "\(loaded) is loaded in this AMS. Choose \(loaded) or a material that dries just as cool.")
        case .tempTooHigh(let max): String(localized: "Maximum \(max)° for this combination.")
        }
    }
}
