import Foundation
import Testing
@testable import PrintBridge

@Suite struct AMSSceneTabsTests {
    typealias Item = AMSSceneTabs.Item

    /// Dual-nozzle report. `units`: (id, attach nibble, type nibble); snow values are packed `ams_id << 8 | slot`.
    private func status(units: [(Int, Int, Int)], snowRight: Int = 0xFFFF, snowLeft: Int = 0xFFFF, externals: Bool = true) throws -> PrinterStatus {
        let trays = #"[{"id":"0","tray_type":"PLA","tray_color":"FF0000FF","remain":50},{"id":"1","tray_type":"PETG","tray_color":"00FF00FF","remain":20}]"#
        let ams = units.map { #"{"id":"\#($0.0)","info":"2\#($0.1)0\#($0.2)","humidity_raw":"20","temp":"25","dry_time":0,"tray":\#(trays)}"# }
        let ext = externals ? #","vir_slot":[{"id":"255","tray_type":"PLA","tray_color":"2E9E3EFF","remain":70},{"id":"254","tray_type":"ABS","tray_color":"1E5BD8FF","remain":40}]"# : ""
        let json = #"{"print":{"device":{"extruder":{"state":16,"info":[{"id":0,"temp":25,"snow":\#(snowRight)},{"id":1,"temp":25,"snow":\#(snowLeft)}]}},"ams":{"ams":[\#(ams.joined(separator: ","))]}\#(ext)}}"#
        return PrinterStatus(state: try JSONDecoder().decode(JSONValue.self, from: Data(json.utf8)))
    }

    @Test func `chips per side are units in order then Ext`() throws {
        // A left, B right, C right, HT1 left
        let s = try status(units: [(0, 1, 3), (1, 0, 3), (2, 0, 3), (128, 1, 4)])
        #expect(AMSSceneTabs.items(side: .left, in: s.ams, dual: true) == [.unit(0), .unit(128), .external])
        #expect(AMSSceneTabs.items(side: .right, in: s.ams, dual: true) == [.unit(1), .unit(2), .external])
        #expect(AMSSceneTabs.title(.unit(128), in: s.ams) == "HT1")
        #expect(AMSSceneTabs.title(.unit(2), in: s.ams) == "C")
    }

    @Test func `a side without units still has the Ext chip`() throws {
        let s = try status(units: [(0, 0, 3)])
        #expect(AMSSceneTabs.items(side: .left, in: s.ams, dual: true) == [.external])
        #expect(AMSSceneTabs.defaultItem(side: .left, in: s.ams, extruders: s.extruders, dual: true) == .external)
        #expect(AMSSceneTabs.items(side: .right, in: try status(units: [], externals: false).ams, dual: false) == [.external])
    }

    @Test func `default is the feeding unit per side, else the first unit`() throws {
        // Right nozzle fed from C (2), left from nothing.
        let s = try status(units: [(0, 1, 3), (1, 1, 3), (2, 0, 3), (3, 0, 3)], snowRight: 3 << 8, snowLeft: 0xFFFF)
        #expect(AMSSceneTabs.defaultItem(side: .right, in: s.ams, extruders: s.extruders, dual: true) == .unit(3))
        #expect(AMSSceneTabs.defaultItem(side: .left, in: s.ams, extruders: s.extruders, dual: true) == .unit(0))
        #expect(AMSSceneTabs.feedingUnitID(in: s.ams, extruders: s.extruders, dual: true) == 3)
    }

    @Test func `default is Ext when an external spool feeds the nozzle`() throws {
        let s = try status(units: [(0, 1, 3), (1, 0, 3)], snowRight: 255 << 8, snowLeft: 254 << 8)
        #expect(AMSSceneTabs.defaultItem(side: .right, in: s.ams, extruders: s.extruders, dual: true) == .external)
        #expect(AMSSceneTabs.defaultItem(side: .left, in: s.ams, extruders: s.extruders, dual: true) == .external)
    }

    @Test func `an external spool of the other side does not count as feeding`() throws {
        let s = try status(units: [(0, 1, 3), (1, 0, 3)], snowRight: 254 << 8)
        #expect(AMSSceneTabs.feedingItem(side: .right, in: s.ams, extruders: s.extruders, dual: true) == nil)
        #expect(AMSSceneTabs.defaultItem(side: .right, in: s.ams, extruders: s.extruders, dual: true) == .unit(1))
    }

    @Test func `a picked chip wins until it disappears`() throws {
        let s = try status(units: [(0, 0, 3), (1, 0, 3)], snowRight: 0 << 8)
        #expect(AMSSceneTabs.resolve(.unit(1), side: .right, in: s.ams, extruders: s.extruders, dual: true) == .unit(1))
        #expect(AMSSceneTabs.resolve(.external, side: .right, in: s.ams, extruders: s.extruders, dual: true) == .external)
        #expect(AMSSceneTabs.resolve(.unit(7), side: .right, in: s.ams, extruders: s.extruders, dual: true) == .unit(0))
        #expect(AMSSceneTabs.resolve(.unit(0), side: .left, in: s.ams, extruders: s.extruders, dual: true) == .external)
    }

    @Test func `feed dot shows only on the feeding chip when it is not selected`() throws {
        let s = try status(units: [(0, 0, 3), (1, 0, 3)], snowRight: 1 << 8)
        func dot(_ item: Item, selected: Item) -> Bool {
            AMSSceneTabs.showsFeedDot(item, selected: selected, side: .right, in: s.ams, extruders: s.extruders, dual: true)
        }
        #expect(dot(.unit(1), selected: .unit(0)))
        #expect(!dot(.unit(1), selected: .unit(1)))
        #expect(!dot(.unit(0), selected: .unit(0)))
        #expect(!dot(.external, selected: .unit(0)))
    }

    @Test func `single nozzle uses only the right side and external 255`() throws {
        var s = try status(units: [(0, 0, 3), (1, 0, 3)])
        let json = #"{"print":{"ams":{"ams":[{"id":"0","tray":[]},{"id":"1","tray":[]}]},"vir_slot":[{"id":"254","tray_type":"PLA"}]}}"#
        s = PrinterStatus(state: try JSONDecoder().decode(JSONValue.self, from: Data(json.utf8)))
        #expect(AMSSceneTabs.sides(dual: false) == [.right])
        #expect(AMSSceneTabs.items(side: .right, in: s.ams, dual: false) == [.unit(0), .unit(1), .external])
        #expect(AMSSceneTabs.externalID(side: .right, in: s.ams, dual: false) == 254)
        #expect(AMSSceneTabs.externalID(side: .right, in: s.ams, dual: true) == 255)
        #expect(AMSSceneTabs.externalID(side: .left, in: s.ams, dual: true) == 254)
    }

    @Test func `a spool is actionable only while its item is drawn on its side`() throws {
        let s = try status(units: [(0, 1, 3), (1, 0, 3), (2, 0, 3)])
        let onB = AMSSlotRef(amsID: 1, slot: 0), onA = AMSSlotRef(amsID: 0, slot: 1), extRight = AMSSlotRef(amsID: 255, slot: 0)
        func shown(_ left: Item, _ right: Item) -> AMSSceneTabs.Shown { [.left: left, .right: right] }
        #expect(AMSSceneTabs.isShown(onB, in: shown(.unit(0), .unit(1)), ams: s.ams, dual: true))
        #expect(!AMSSceneTabs.isShown(onB, in: shown(.unit(0), .unit(2)), ams: s.ams, dual: true))
        #expect(!AMSSceneTabs.isShown(onB, in: shown(.unit(0), .external), ams: s.ams, dual: true))
        #expect(AMSSceneTabs.isShown(onA, in: shown(.unit(0), .external), ams: s.ams, dual: true))
        #expect(!AMSSceneTabs.isShown(onA, in: shown(.external, .unit(1)), ams: s.ams, dual: true))
        #expect(AMSSceneTabs.isShown(extRight, in: shown(.unit(0), .external), ams: s.ams, dual: true))
        #expect(!AMSSceneTabs.isShown(extRight, in: shown(.external, .unit(1)), ams: s.ams, dual: true))
        // 254 is the left external spool: not drawn when the left half shows a unit.
        #expect(!AMSSceneTabs.isShown(AMSSlotRef(amsID: 254, slot: 0), in: shown(.unit(0), .external), ams: s.ams, dual: true))
    }

    @Test func `the card follows the drawn unit and hides when only Ext is drawn`() {
        func shown(_ left: Item?, _ right: Item?) -> AMSSceneTabs.Shown {
            var d: AMSSceneTabs.Shown = [:]; d[.left] = left; d[.right] = right; return d
        }
        #expect(AMSSceneTabs.visibleUnitID(preferred: 1, shown: shown(.unit(0), .unit(1))) == 1)
        #expect(AMSSceneTabs.visibleUnitID(preferred: 2, shown: shown(.unit(0), .unit(1))) == 0)
        #expect(AMSSceneTabs.visibleUnitID(preferred: 1, shown: shown(.unit(0), .external)) == 0)
        #expect(AMSSceneTabs.visibleUnitID(preferred: 1, shown: shown(.external, .external)) == nil)
        #expect(AMSSceneTabs.visibleUnitID(preferred: nil, shown: shown(nil, .unit(3))) == 3)
    }

    @Test func `chip accessibility names side, selection and feeding`() throws {
        let s = try status(units: [(0, 1, 3), (128, 0, 4)])
        #expect(AMSSceneTabs.accessibilityLabel(.unit(0), side: .left, isSelected: true, isFeeding: false, in: s.ams, dual: true) == "AMS A, left, selected")
        #expect(AMSSceneTabs.accessibilityLabel(.external, side: .left, isSelected: false, isFeeding: true, in: s.ams, dual: true) == "External spool, left, feeding")
        #expect(AMSSceneTabs.accessibilityLabel(.unit(128), side: .right, isSelected: false, isFeeding: false, in: s.ams, dual: true) == "HT1, right")
        #expect(AMSSceneTabs.accessibilityLabel(.unit(0), side: .right, isSelected: false, isFeeding: false, in: s.ams, dual: false) == "AMS A")
    }

    // MARK: Layout

    private func spec(_ id: Int, _ side: AMSSceneLayout.Side, slots: Int = 4, ht: Bool = false) -> AMSSceneLayout.UnitSpec {
        .init(id: id, slotCount: slots, isHighTemp: ht, side: side)
    }

    @Test func `dual layout keeps both halves with Ext on a side`() {
        let l = AMSSceneLayout(width: 326, units: [spec(0, .right), spec(254, .left, slots: 1)], large: false, dual: true)
        #expect(l.dashedX == 163)
        let ext = l.units.first { $0.id == 254 }!, unit = l.units.first { $0.id == 0 }!
        #expect(ext.housing.maxX + l.pillWidth < 163 && unit.housing.minX > 163)
        #expect(ext.spools.count == 1 && ext.housing.height == unit.housing.height)
    }

    @Test func `dual layout with no unit on a side still splits the width`() {
        let l = AMSSceneLayout(width: 326, units: [spec(1, .right)], large: false, dual: true)
        #expect(l.dashedX == 163 && l.units[0].housing.minX > 163)
        #expect(l.leftRegion.upperBound < 163 && l.rightRegion.lowerBound > 163)
    }

    @Test func `shown unit is as large as in the old two unit view`() {
        let old = AMSSceneLayout(width: 326, units: [spec(0, .left), spec(1, .right)], large: false)
        let new = AMSSceneLayout(width: 326, units: [spec(0, .left), spec(1, .right)], large: false, dual: true)
        #expect(old.units == new.units)
    }

    @Test func `one unit and HT per side fit inside their half`() {
        let l = AMSSceneLayout(width: 326, units: [spec(0, .left), spec(128, .right, slots: 1, ht: true)], large: true, dual: true)
        for u in l.units { #expect(u.housing.minX >= 0 && u.pill.maxX <= 326) }
        #expect(l.units[1].housing.width < l.units[0].housing.width)
    }

    @Test func `chips are touch targets that scroll when crowded`() {
        let l = AMSSceneLayout(width: 326, units: [], large: false, dual: true)
        for count in 1...6 {
            for side in [AMSSceneLayout.Side.left, .right] {
                let frames = l.chipFrames(side: side, count: count)
                #expect(frames.count == count)
                #expect(frames.allSatisfy { $0.width >= Size.touchTarget && $0.height <= AMSSceneLayout.tabsHeight })
                #expect(AMSSceneLayout.tabsHeight >= Size.touchTarget)
                #expect(frames[0].minX == l.region(side).lowerBound)
                #expect(zip(frames, frames.dropFirst()).allSatisfy { $0.maxX <= $1.minX })
                if count <= 3 { #expect(frames.last!.maxX <= l.region(side).upperBound) }
            }
        }
    }

    // MARK: Ext load / unload parameters

    @Test func `external spool selection yields ams id 254 or 255 with the matching extruder`() throws {
        let s = try status(units: [(0, 1, 3), (1, 0, 3)])
        let left = AMSSlotRef(amsID: 254, slot: 0), right = AMSSlotRef(amsID: 255, slot: 0)
        #expect(AMSSpoolSelection.extruder(for: left, in: s.ams) == 1)
        #expect(AMSSpoolSelection.extruder(for: right, in: s.ams) == 0)
        #expect(AMSSpoolSelection.canLoad(left, in: s.ams) && AMSSpoolSelection.canUnload(right, in: s.ams))
        #expect(AMSSpoolSelection.resolve(left, in: s.ams) == left)
        let load = AMSAction.Load(amsID: left.amsID, slotID: left.slot, extruder: AMSSpoolSelection.extruder(for: left, in: s.ams))
        #expect(String(decoding: try load.body(), as: UTF8.self).contains(#""ams_id":254"#))
        let unload = AMSAction.Unload(amsID: right.amsID, extruder: AMSSpoolSelection.extruder(for: right, in: s.ams))
        let object = try #require(try JSONSerialization.jsonObject(with: unload.body()) as? [String: Any])
        let params = try #require(object["params"] as? [String: Int])
        #expect(params == ["ams_id": 255, "extruder": 0])
    }

    @Test func `dark filament tint is lifted, light colours are kept`() {
        let black = RGB(hex: 0x000000), green = RGB(hex: 0x00FF00), white = RGB(hex: 0xFFFFFF)
        #expect(AMSVisual.spoolTint(black) == AMSVisual.lighter(black, by: 0.25))
        #expect(AMSVisual.spoolTint(black).red > 0.2)
        #expect(AMSVisual.spoolTint(green) == green)
        #expect(AMSVisual.spoolTint(white) == white)
    }
}
