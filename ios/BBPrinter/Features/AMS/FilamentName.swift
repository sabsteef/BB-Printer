import SwiftUI

/// Which filament exactly is in a spool, from what the printer reports. Pure so it is unit-tested.
nonisolated enum FilamentName {
    /// Generic filament ids (`tray_info_idx`) as named in the Bambu Studio system profiles. A spool without a chip
    /// reports one of these. Facts for interoperability; checked against the profiles on 2026-12-09.
    static let generic: [String: String] = [
        "GFL99": "Generic PLA", "GFL98": "Generic PLA-CF", "GFL96": "Generic PLA Silk", "GFL95": "Generic PLA High Speed",
        "GFG99": "Generic PETG", "GFG98": "Generic PETG-CF", "GFG97": "Generic PCTG", "GFG96": "Generic PETG HF",
        "GFB99": "Generic ABS", "GFB98": "Generic ASA", "GFC99": "Generic PC",
        "GFN99": "Generic PA", "GFN98": "Generic PA-CF", "GFN97": "Generic PPA-CF", "GFN96": "Generic PPA-GF",
        "GFT98": "Generic PPS-CF", "GFT97": "Generic PPS",
        "GFU99": "Generic TPU", "GFU98": "Generic TPU for AMS",
        "GFS99": "Generic PVA", "GFS98": "Generic HIPS", "GFS97": "Generic BVOH",
        "GFP99": "Generic PE", "GFP98": "Generic PE-CF", "GFP97": "Generic PP", "GFP96": "Generic PP-CF", "GFP95": "Generic PP-GF",
        "GFR99": "Generic EVA", "GFR98": "Generic PHA",
    ]

    /// Full name: the spool's own line ("PETG Matte"), else the profile of its filament id from the slicer's
    /// `catalog` or the generic table ("Generic PETG HF"), else the material. nil for an empty slot.
    static func full(_ spool: AMSStatus.Spool, catalog: [String: String] = [:]) -> String? {
        name(material: spool.material, subBrand: spool.subBrand, trayInfoIdx: spool.trayInfoIdx, catalog: catalog)
    }

    static func name(material: String?, subBrand: String?, trayInfoIdx: String?, catalog: [String: String] = [:]) -> String? {
        guard let material else { return nil }
        if let subBrand, !subBrand.isEmpty { return subBrand }
        if let id = trayInfoIdx, let name = catalog[id] ?? generic[id] { return name }
        return material
    }

    /// Spoken-style colour name of a spool colour ("white", "transparent"); nil when unknown.
    static func colourName(hex: String?) -> String? {
        switch AMSVisual.fill(for: AMSStatus.Spool(id: 0, material: "", subBrand: nil, colorHex: hex, remainPercent: nil)) {
        case .solid(let rgb): AMSVisual.colorName(rgb)
        case .transparent: String(localized: "transparent")
        default: nil
        }
    }

    /// Short label for the slot drawing: the spool's own line when it has one, else the material.
    static func short(_ spool: AMSStatus.Spool) -> String? {
        guard spool.material != nil else { return nil }
        return spool.subBrand ?? spool.material
    }

    /// "Read from the chip · 230–260 °C · GFG03".
    static func details(_ spool: AMSStatus.Spool) -> String {
        var parts = [spool.hasTag ? String(localized: "Read from the chip") : String(localized: "Set by hand")]
        if let range = spool.nozzleRange { parts.append("\(range.lowerBound)–\(range.upperBound) °C") }
        if let id = spool.trayInfoIdx { parts.append(id) }
        return parts.joined(separator: " · ")
    }
}

/// The selected spool: which filament exactly, where that comes from, and the flow calibration the printer uses.
struct SpoolInfoRow: View {
    let name: String
    let spool: AMSStatus.Spool
    var calibration: SpoolCalibration?
    var catalog: [String: String] = [:]

    var body: some View {
        if let full = FilamentName.full(spool, catalog: catalog) {
            VStack(alignment: .leading, spacing: Spacing.xs) {
                Text(verbatim: "\(name) · \(full)").font(Typography.cardTitle)
                Text(FilamentName.details(spool)).font(.footnote).foregroundStyle(.secondary)
                if let calibration {
                    Text(calibration.text).font(.footnote).foregroundStyle(.secondary)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .accessibilityElement(children: .combine)
        }
    }
}
