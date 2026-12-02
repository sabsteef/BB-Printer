import Foundation

/// Tab chips of the AMS scene: per nozzle side one chip per AMS unit plus an always-present "Ext" chip.
/// Pure so it is unit-tested; the scene only draws what this says.
nonisolated enum AMSSceneTabs {
    typealias Side = AMSSceneLayout.Side

    enum Item: Hashable {
        case unit(Int)
        case external
    }

    /// Sides drawn: both on dual-nozzle printers, else only the main (right) one at full width.
    static func sides(dual: Bool) -> [Side] { dual ? [.left, .right] : [.right] }

    static func side(of unit: AMSStatus.Unit, dual: Bool) -> Side { dual && AMSVisual.isLeft(unit) ? .left : .right }

    /// Side an external spool belongs to: 254 left on dual printers, everything else right.
    static func side(ofExternal id: Int, dual: Bool) -> Side { dual && id == 254 ? .left : .right }

    /// Side the spool of a slot reference belongs to.
    static func side(of ref: AMSSlotRef, in ams: AMSStatus, dual: Bool) -> Side {
        if ref.amsID >= 254 { return side(ofExternal: ref.amsID, dual: dual) }
        return ams.units.first { $0.id == ref.amsID }.map { side(of: $0, dual: dual) } ?? .right
    }

    static func item(of ref: AMSSlotRef) -> Item { ref.amsID >= 254 ? .external : .unit(ref.amsID) }

    /// Chips of a side in report order, the external spool last.
    static func items(side: Side, in ams: AMSStatus, dual: Bool) -> [Item] {
        ams.units.filter { self.side(of: $0, dual: dual) == side }.map { .unit($0.id) } + [.external]
    }

    /// Dual: 254 left, 255 right. Single nozzle: the reported external spool (255 preferred), else 255.
    static func externalID(side: Side, in ams: AMSStatus, dual: Bool) -> Int {
        if dual { return side == .left ? 254 : 255 }
        return ams.externalSpools.first { $0.id == 255 }?.id ?? ams.externalSpools.first?.id ?? 255
    }

    /// The spool the side's nozzle is fed from (extruder `snow`): extruder 1 left, 0 right.
    static func feedingTray(side: Side, extruders: [PrinterStatus.Extruder], dual: Bool) -> TrayRef? {
        extruders.first { $0.id == (dual && side == .left ? 1 : 0) }?.loadedTray
    }

    /// The chip that holds the spool feeding the side, when that chip exists on the side.
    static func feedingItem(side: Side, in ams: AMSStatus, extruders: [PrinterStatus.Extruder], dual: Bool) -> Item? {
        guard let tray = feedingTray(side: side, extruders: extruders, dual: dual) else { return nil }
        let item = item(of: AMSSlotRef(amsID: tray.amsID, slot: tray.slot))
        guard items(side: side, in: ams, dual: dual).contains(item) else { return nil }
        if item == .external, tray.amsID != externalID(side: side, in: ams, dual: dual) { return nil }
        return item
    }

    /// Feeding chip, else the first unit, else Ext.
    static func defaultItem(side: Side, in ams: AMSStatus, extruders: [PrinterStatus.Extruder], dual: Bool) -> Item {
        feedingItem(side: side, in: ams, extruders: extruders, dual: dual) ?? items(side: side, in: ams, dual: dual).first ?? .external
    }

    /// A picked chip that still exists, else the default.
    static func resolve(_ picked: Item?, side: Side, in ams: AMSStatus, extruders: [PrinterStatus.Extruder], dual: Bool) -> Item {
        if let picked, items(side: side, in: ams, dual: dual).contains(picked) { return picked }
        return defaultItem(side: side, in: ams, extruders: extruders, dual: dual)
    }

    /// Small teal dot: the spool feeding the nozzle sits behind another chip.
    static func showsFeedDot(_ item: Item, selected: Item, side: Side, in ams: AMSStatus, extruders: [PrinterStatus.Extruder], dual: Bool) -> Bool {
        item != selected && feedingItem(side: side, in: ams, extruders: extruders, dual: dual) == item
    }

    /// Unit the detail screen starts on when none was requested: the one feeding a nozzle.
    static func feedingUnitID(in ams: AMSStatus, extruders: [PrinterStatus.Extruder], dual: Bool) -> Int? {
        for side in sides(dual: dual) {
            if case .unit(let id)? = feedingItem(side: side, in: ams, extruders: extruders, dual: dual) { return id }
        }
        return nil
    }

    /// What each half currently draws, as reported by the scene.
    typealias Shown = [Side: Item]

    /// A spool can only be acted on while its unit (or the external spool) is the one drawn on its side.
    static func isShown(_ ref: AMSSlotRef, in shown: Shown, ams: AMSStatus, dual: Bool) -> Bool {
        shown[side(of: ref, in: ams, dual: dual)] == item(of: ref)
    }

    /// The unit the detail card follows: the preferred one when drawn, else the first drawn unit (left first), else nil (Ext only).
    static func visibleUnitID(preferred: Int?, shown: Shown) -> Int? {
        let drawn: [Int] = [Side.left, .right].compactMap { if case .unit(let id)? = shown[$0] { id } else { nil } }
        if let preferred, drawn.contains(preferred) { return preferred }
        return drawn.first
    }

    // MARK: Text

    static func title(_ item: Item, in ams: AMSStatus) -> String {
        switch item {
        case .external: String(localized: "Ext")
        case .unit(let id): ams.units.first { $0.id == id }.map(AMSVisual.unitLabel) ?? String(localized: "unknown")
        }
    }

    /// "AMS A, left, selected, feeding" / "External spool, right, feeding".
    static func accessibilityLabel(_ item: Item, side: Side, isSelected: Bool, isFeeding: Bool, in ams: AMSStatus, dual: Bool) -> String {
        var parts: [String]
        switch item {
        case .external: parts = [String(localized: "External spool")]
        case .unit(let id):
            let label = ams.units.first { $0.id == id }.map(AMSVisual.unitLabel) ?? String(localized: "unknown")
            parts = [id >= 128 ? label : String(localized: "AMS \(label)")]
        }
        if dual { parts.append(side == .left ? String(localized: "left") : String(localized: "right")) }
        if isSelected { parts.append(String(localized: "selected")) }
        if isFeeding { parts.append(String(localized: "feeding")) }
        return parts.joined(separator: ", ")
    }
}
