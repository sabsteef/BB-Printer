import Foundation

nonisolated struct TrayKey: Hashable, Sendable {
    let amsID: Int
    let slotID: Int
}

/// One spool position the printer could feed a filament from.
nonisolated struct PrintTray: Equatable, Identifiable, Sendable {
    let key: TrayKey
    let label: String
    let material: String?
    let subBrand: String?
    let colorHex: String?
    /// 0 right, 1 left, from the AMS unit's `info`; nil for external spools and units that do not say.
    var attachedExtruder: Int? = nil
    /// False for an AMS whose extruder is missing or shared: the bridge then refuses it (`tray_extruder_unknown`).
    var extruderReported = true
    /// Bambu filament id of the loaded spool; nil when unknown.
    var trayInfoIdx: String? = nil

    var id: TrayKey { key }
    var isEmpty: Bool { material == nil }
    /// Which filament exactly ("PETG Matte", "Generic PETG HF"); nil for an empty position.
    func filamentName(catalog: [String: String] = [:]) -> String? {
        FilamentName.name(material: material, subBrand: subBrand, trayInfoIdx: trayInfoIdx, catalog: catalog)
    }
    /// "white"; nil when empty or unknown.
    var colourName: String? { isEmpty ? nil : FilamentName.colourName(hex: colorHex) }
    var isExternal: Bool { key.amsID == 254 || key.amsID == 255 }
    var isHT: Bool { (128...135).contains(key.amsID) }
    /// 0 right, 1 left.
    var extruder: Int? {
        switch key.amsID {
        case 255: 0
        case 254: 1
        default: attachedExtruder
        }
    }
}

/// Why a spool cannot be chosen for a filament (mirrors the bridge's refusals; the bridge decides in the end).
nonisolated enum TrayBlock: Equatable, Sendable {
    case empty, ht, tpuOnlyRightExternal, otherExtruder, extruderUnknown, taken

    var text: String {
        switch self {
        case .empty: String(localized: "Empty")
        case .ht: String(localized: "AMS HT not supported yet")
        case .tpuOnlyRightExternal: String(localized: "TPU only via the right external spool")
        case .otherExtruder: String(localized: "Belongs to the other extruder")
        case .extruderUnknown: String(localized: "Extruder of this AMS unknown")
        case .taken: String(localized: "Already chosen for another filament")
        }
    }
}

nonisolated enum PrintRules {
    /// Every spool position the printer reports, AMS units first, external spools last.
    static func trays(from ams: AMSStatus) -> [PrintTray] {
        var result: [PrintTray] = []
        for unit in ams.units {
            let isHT = (128...135).contains(unit.id)
            let attached = unit.extruderAttach.flatMap { [0, 1].contains($0) ? $0 : nil }
            for spool in unit.slots {
                let slot = isHT ? 0 : spool.id
                let letter = isHT ? "HT\(unit.id - 127)" : unitLetter(unit.id)
                result.append(PrintTray(key: TrayKey(amsID: unit.id, slotID: slot),
                                        label: isHT ? letter : "\(letter)\(slot + 1)",
                                        material: spool.material, subBrand: spool.subBrand, colorHex: spool.colorHex,
                                        attachedExtruder: attached, extruderReported: isHT || attached != nil,
                                        trayInfoIdx: spool.trayInfoIdx))
            }
        }
        for spool in ams.externalSpools where spool.id == 254 || spool.id == 255 {
            result.append(PrintTray(key: TrayKey(amsID: spool.id, slotID: 0),
                                    label: spool.id == 255 ? String(localized: "External right") : String(localized: "External left"),
                                    material: spool.material, subBrand: spool.subBrand, colorHex: spool.colorHex,
                                    trayInfoIdx: spool.trayInfoIdx))
        }
        return result
    }

    /// Where a filament for one nozzle can come from: the AMS units on that side and its external spool.
    /// `extruder` is 0 right or 1 left; anything else gives an empty list.
    static func sideSources(extruder: Int, trays: [PrintTray]) -> [String] {
        guard extruder == 0 || extruder == 1 else { return [] }
        let units = Set(trays.filter { !$0.isExternal && !$0.isHT && $0.extruder == extruder }.map(\.key.amsID)).sorted()
        let external = extruder == 0 ? String(localized: "external right") : String(localized: "external left")
        return units.map { String(localized: "AMS \(unitLetter($0))") } + [external]
    }

    /// "Needs a spool on the right nozzle: AMS B or external right"; nil when the nozzle is not known.
    static func needsSpoolText(extruder: Int, trays: [PrintTray]) -> String? {
        let sources = sideSources(extruder: extruder, trays: trays)
        guard !sources.isEmpty else { return nil }
        let list = sources.formatted(.list(type: .or, width: .standard))
        return extruder == 0 ? String(localized: "Needs a spool on the right nozzle: \(list)")
                             : String(localized: "Needs a spool on the left nozzle: \(list)")
    }

    static func unitLetter(_ id: Int) -> String {
        guard (0...25).contains(id), let scalar = UnicodeScalar(65 + id) else { return "AMS \(id)" }
        return String(Character(scalar))
    }

    static func isTPUFamily(_ type: String) -> Bool {
        let upper = type.uppercased()
        return ["TPU", "TPE", "PEBA"].contains { upper.hasPrefix($0) }
    }

    static func block(_ tray: PrintTray, for filament: FilamentMeta, taken: Set<TrayKey>) -> TrayBlock? {
        if tray.isEmpty { return .empty }
        if tray.isHT { return .ht }
        if (isTPUFamily(filament.type) || tray.material.map(isTPUFamily) == true) && tray.key.amsID != 255 {
            return .tpuOnlyRightExternal
        }
        if !tray.extruderReported { return .extruderUnknown }
        if let extruder = tray.extruder, filament.extruder == 0 || filament.extruder == 1, extruder != filament.extruder {
            return .otherExtruder
        }
        if taken.contains(tray.key) { return .taken }
        return nil
    }

    /// Advisory: the bridge compares material families. Equal, or one a prefix of the other ("PLA" and "PLA-CF").
    static func materialMismatch(filament: String, tray: String?) -> Bool {
        guard let tray, !filament.isEmpty else { return false }
        let a = filament.uppercased().trimmingCharacters(in: .whitespaces)
        let b = tray.uppercased().trimmingCharacters(in: .whitespaces)
        return !(a == b || a.hasPrefix(b) || b.hasPrefix(a))
    }

    /// RGB distance (max about 441) above which a spool colour visibly differs; same threshold as the bridge.
    static let colorMismatchDistance = 80.0

    /// Advisory: false when either colour is unknown (the bridge warns on that too, but a swatch says more).
    static func colorMismatch(filament: String, tray: String?) -> Bool {
        guard let a = rgb(filament), let b = rgb(tray ?? "") else { return false }
        let d = ((a.0 - b.0) * (a.0 - b.0) + (a.1 - b.1) * (a.1 - b.1) + (a.2 - b.2) * (a.2 - b.2)).squareRoot()
        return d > colorMismatchDistance
    }

    private static func rgb(_ hex: String) -> (Double, Double, Double)? {
        let digits = hex.hasPrefix("#") ? String(hex.dropFirst()) : hex
        guard digits.count == 6 || digits.count == 8, let value = UInt32(digits.prefix(6), radix: 16) else { return nil }
        return (Double(value >> 16 & 0xFF), Double(value >> 8 & 0xFF), Double(value & 0xFF))
    }

    static func extruderName(_ extruder: Int) -> String? {
        switch extruder {
        case 0: String(localized: "Right")
        case 1: String(localized: "Left")
        default: nil
        }
    }

    /// Plain-language name of a tray the printer no longer reports, e.g. from a stale suggestion.
    static func fallbackLabel(_ key: TrayKey) -> String {
        switch key.amsID {
        case 255: String(localized: "External right")
        case 254: String(localized: "External left")
        case 128...135: "HT\(key.amsID - 127)"
        default: "\(unitLetter(key.amsID))\(key.slotID + 1)"
        }
    }
}
