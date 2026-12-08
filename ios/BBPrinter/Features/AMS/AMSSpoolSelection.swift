import Foundation

/// Which spool is selected in the AMS detail scene and what load/unload then means. Pure so it is unit-tested.
nonisolated enum AMSSpoolSelection {
    /// Extruder a spool feeds: external 255 right (0), 254 left (1), units by their attach point (0/1 only).
    static func extruder(for ref: AMSSlotRef, in ams: AMSStatus) -> Int? {
        switch ref.amsID {
        case 255: return 0
        case 254: return 1
        default:
            guard let attach = ams.units.first(where: { $0.id == ref.amsID })?.extruderAttach, attach == 0 || attach == 1 else { return nil }
            return attach
        }
    }

    static func side(_ extruder: Int) -> String { extruder == 1 ? String(localized: "left") : String(localized: "right") }

    static func spool(_ ref: AMSSlotRef, in ams: AMSStatus) -> AMSStatus.Spool? {
        if ref.amsID >= 254 { return ams.externalSpools.first { $0.id == ref.amsID } }
        return ams.units.first { $0.id == ref.amsID }?.slots.first { $0.id == ref.slot }
    }

    /// "A1", "HT1", "External right".
    static func name(_ ref: AMSSlotRef, in ams: AMSStatus) -> String {
        if ref.amsID >= 254 { return AMSVisual.externalLabel(ref.amsID, count: ams.externalSpools.count) }
        guard let unit = ams.units.first(where: { $0.id == ref.amsID }) else { return "AMS" }
        return AMSVisual.slotLabel(unit: unit, slot: ref.slot)
    }

    /// A selection that no longer exists in the report is dropped.
    static func resolve(_ selection: AMSSlotRef?, in ams: AMSStatus) -> AMSSlotRef? {
        guard let selection, spool(selection, in: ams) != nil else { return nil }
        return selection
    }

    /// Tapping the selected spool again keeps it selected.
    static func canLoad(_ selection: AMSSlotRef?, in ams: AMSStatus) -> Bool {
        guard let selection, let spool = spool(selection, in: ams) else { return false }
        return !spool.isEmpty
    }

    /// Only spools without an RFID chip can be told what they hold; the printer reads chipped spools itself.
    static func canEdit(_ selection: AMSSlotRef?, in ams: AMSStatus) -> Bool {
        guard let selection, let spool = spool(selection, in: ams) else { return false }
        return !spool.hasTag
    }

    static func canUnload(_ selection: AMSSlotRef?, in ams: AMSStatus) -> Bool { resolve(selection, in: ams) != nil }

    static func loadLabel(_ selection: AMSSlotRef?, in ams: AMSStatus) -> String {
        guard let selection = resolve(selection, in: ams) else { return String(localized: "Load") }
        return String(localized: "Load \(name(selection, in: ams))")
    }

    static func unloadLabel(_ selection: AMSSlotRef?, in ams: AMSStatus) -> String {
        guard let selection = resolve(selection, in: ams), let e = extruder(for: selection, in: ams) else { return String(localized: "Unload") }
        return String(localized: "Unload (\(side(e)))")
    }

    /// Confirmation title: "Load A1 into the left nozzle?" (side only when known).
    static func loadTitle(_ ref: AMSSlotRef, in ams: AMSStatus) -> String {
        let n = name(ref, in: ams)
        guard let e = extruder(for: ref, in: ams) else { return String(localized: "Load \(n)?") }
        return String(localized: "Load \(n) into the \(nozzle(e))?")
    }

    static func unloadTitle(_ ref: AMSSlotRef, in ams: AMSStatus) -> String {
        guard let e = extruder(for: ref, in: ams) else { return String(localized: "Unload filament?") }
        return String(localized: "Unload filament from the \(nozzle(e))?")
    }

    private static func nozzle(_ extruder: Int) -> String { extruder == 1 ? String(localized: "left nozzle") : String(localized: "right nozzle") }
}
