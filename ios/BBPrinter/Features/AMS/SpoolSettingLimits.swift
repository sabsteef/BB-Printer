import Foundation

/// What the bridge accepts for `ams_slot_set` (material allow-list, nozzle temperature caps), so the sheet only
/// offers valid settings. The bridge re-checks everything. Pure so it is unit-tested.
nonisolated enum SpoolSettingLimits {
    static let minTemp = 150
    static let maxTemp = 300
    /// Widest min-max range the bridge accepts.
    static let maxSpan = 60
    static let tempStep = 5
    /// The only external spool TPU may be set on (right, feeds the main extruder).
    static let tpuSpoolID = 255

    /// Highest nozzle temperature per material: the bridge's `slotTempMax`.
    static let capByMaterial: [String: Int] = [
        "PLA": 240, "PLA-CF": 250, "PETG": 270, "PETG-CF": 270,
        "ABS": 280, "ASA": 280, "PC": 300, "PA": 300, "PA-CF": 300,
        "PPS-CF": 300, "TPU": 250, "PVA": 250, "BVOH": 250, "HIPS": 270,
    ]

    /// Usual nozzle range for a new setting of this material.
    static let defaultRange: [String: ClosedRange<Int>] = [
        "PLA": 190...230, "PLA-CF": 210...240, "PETG": 220...260, "PETG-CF": 230...260,
        "ABS": 240...270, "ASA": 240...270, "PC": 260...290, "PA": 260...290, "PA-CF": 260...290,
        "PPS-CF": 280...300, "TPU": 200...240, "PVA": 190...240, "BVOH": 190...240, "HIPS": 220...260,
    ]

    /// Materials offered for this spool, in a fixed order. Only types with a generic filament id on the bridge.
    static func materials(amsID: Int) -> [String] {
        let all = ["PLA", "PLA-CF", "PETG", "PETG-CF", "ABS", "ASA", "PC", "PA", "PA-CF", "PPS-CF", "TPU", "PVA", "BVOH", "HIPS"]
        return all.filter { $0 != "TPU" || amsID == tpuSpoolID }
    }

    static func cap(for material: String) -> Int { min(capByMaterial[material] ?? maxTemp, maxTemp) }

    /// Starting range for the sheet: the spool's own range when valid for the material, else the default.
    static func initialRange(material: String, current: ClosedRange<Int>?) -> ClosedRange<Int> {
        if let current, isValid(current, material: material) { return current }
        return defaultRange[material] ?? 200...240
    }

    static func isValid(_ range: ClosedRange<Int>, material: String) -> Bool {
        range.lowerBound >= minTemp && range.upperBound <= cap(for: material) && range.upperBound - range.lowerBound <= maxSpan
    }

    /// Stepper bounds that keep lowest <= highest and the span within `maxSpan`.
    static func lowestRange(highest: Int) -> ClosedRange<Int> { max(minTemp, highest - maxSpan)...max(minTemp, highest) }

    static func highestRange(lowest: Int, material: String) -> ClosedRange<Int> {
        let top = min(cap(for: material), lowest + maxSpan)
        return min(lowest, top)...top
    }

    /// Range after the material changed: clamped under the new cap and inside the span.
    static func clamped(_ range: ClosedRange<Int>, material: String) -> ClosedRange<Int> {
        let hi = min(range.upperBound, cap(for: material))
        let lo = min(max(range.lowerBound, hi - maxSpan, minTemp), hi)
        return lo...hi
    }

    /// The printer's filament id is kept when the material stays the same (e.g. a specific PETG profile); a new
    /// material gets the bridge's generic id.
    static func infoIdx(material: String, spool: AMSStatus.Spool?) -> String? {
        guard let spool, spool.material?.uppercased() == material else { return nil }
        return spool.trayInfoIdx
    }

    /// "RRGGBBAA" from colour components 0...1 (clamped).
    static func hex(red: Double, green: Double, blue: Double, alpha: Double) -> String {
        [red, green, blue, alpha].map { String(UInt8((min(max($0, 0), 1) * 255).rounded()), radix: 16, uppercase: true).leftPadded() }.joined()
    }
}

nonisolated private extension String {
    func leftPadded() -> String { count < 2 ? "0" + self : self }
}
