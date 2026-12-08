import Foundation

/// Which AMS unit the detail screen shows. Pure so it is unit-tested.
nonisolated enum AMSUnitSelection {
    /// Navigation value from the dashboard: `unitID` nil means "first unit" ("Meer"); `solo` opens that one unit full screen.
    struct Route: Hashable {
        let unitID: Int?
        var solo = false
        /// The external spool tapped (254 left, 255 right): the overview opens with Ext on that side.
        var externalID: Int? = nil
    }

    /// The requested unit when it exists, else the first unit, else nil.
    static func resolve(_ requested: Int?, in units: [AMSStatus.Unit]) -> Int? {
        if let requested, units.contains(where: { $0.id == requested }) { return requested }
        return units.first?.id
    }

    /// Unit a scene tap belongs to; external spools (254/255) belong to none.
    static func unitID(for target: AMSSceneTarget, in units: [AMSStatus.Unit]) -> Int? {
        let id: Int
        switch target {
        case .slot(let ref): id = ref.amsID
        case .humidity(let unitID), .unit(let unitID): id = unitID
        }
        return units.contains { $0.id == id } ? id : nil
    }

    /// "A · Left" segment title (side only on dual-extruder printers).
    static func segmentTitle(_ unit: AMSStatus.Unit, dual: Bool) -> String { AMSVisual.caption(unit, dual: dual) }

    /// "AMS A, left, open" (VoiceOver for the housing).
    static func accessibilityLabel(_ unit: AMSStatus.Unit, dual: Bool, action: String = String(localized: "open")) -> String {
        let name = unit.id >= 128 ? AMSVisual.unitLabel(unit) : "AMS \(AMSVisual.unitLabel(unit))"
        let side = dual ? (AMSVisual.isLeft(unit) ? ", \(String(localized: "left"))" : ", \(String(localized: "right"))") : ""
        return "\(name)\(side), \(action)"
    }
}
