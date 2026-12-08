import Foundation
import Testing
@testable import BBPrinter

@Suite struct SpoolSettingTests {
    private func sorted(_ data: Data) throws -> String {
        let object = try JSONSerialization.jsonObject(with: data)
        return String(decoding: try JSONSerialization.data(withJSONObject: object, options: [.sortedKeys]), as: UTF8.self)
    }

    /// Trimmed from a real H2D report: A1 has a chip, A2 not, external right without chip.
    private let report = """
    {"print":{"ams":{"ams":[{"id":"0","tray":[
      {"id":"0","tray_type":"PETG","tray_color":"000000FF","tag_uid":"0A79372A00000100",
       "tray_uuid":"580BAED4D8DB4497A2759D10D6EB07F7","tray_info_idx":"GFG03","nozzle_temp_min":"230","nozzle_temp_max":"260"},
      {"id":"1","tray_type":"PETG","tray_color":"FFFFFFFF","tag_uid":"0000000000000000",
       "tray_uuid":"00000000000000000000000000000000","tray_info_idx":"GFG96","nozzle_temp_min":"220","nozzle_temp_max":"270"},
      {"id":"2","state":10},{"id":"3","state":10}]}]},
     "vir_slot":[{"id":"255","tray_type":"PETG","tray_color":"000000FF","tag_uid":"0000000000000000"}]}}
    """

    private func ams() throws -> AMSStatus {
        try #require(PrinterStatus(state: JSONDecoder().decode(JSONValue.self, from: Data(report.utf8))).ams)
    }

    @Test func `the RFID chip and the nozzle range are read from the report`() throws {
        let ams = try ams()
        let slots = try #require(ams.units.first).slots
        #expect(slots[0].hasTag)
        #expect(!slots[1].hasTag)
        #expect(slots[1].nozzleRange == 220...270)
        #expect(!slots[2].hasTag)
        #expect(ams.externalSpools.first?.hasTag == false)
    }

    @Test func `only spools without a chip can be edited`() throws {
        let ams = try ams()
        #expect(!AMSSpoolSelection.canEdit(AMSSlotRef(amsID: 0, slot: 0), in: ams))
        #expect(AMSSpoolSelection.canEdit(AMSSlotRef(amsID: 0, slot: 1), in: ams))
        #expect(AMSSpoolSelection.canEdit(AMSSlotRef(amsID: 0, slot: 2), in: ams))
        #expect(AMSSpoolSelection.canEdit(AMSSlotRef(amsID: 255, slot: 0), in: ams))
        #expect(!AMSSpoolSelection.canEdit(nil, in: ams))
        #expect(!AMSSpoolSelection.canEdit(AMSSlotRef(amsID: 3, slot: 0), in: ams))
    }

    @Test func `slot set encodes the bridge parameters and leaves out a missing filament id`() throws {
        let action = AMSAction.SlotSet(amsID: 0, slotID: 1, trayType: "PLA", color: "FF0000FF", tempMin: 190, tempMax: 230)
        #expect(try sorted(action.body()) == #"{"action":"ams_slot_set","params":{"ams_id":0,"color":"FF0000FF","slot_id":1,"temp_max":230,"temp_min":190,"tray_type":"PLA"}}"#)
        var kept = action
        kept.infoIdx = "GFG96"
        #expect(try sorted(kept.body()).contains(#""info_idx":"GFG96""#))
    }

    @Test func `TPU is offered only on the right external spool`() {
        #expect(SpoolSettingLimits.materials(amsID: 255).contains("TPU"))
        #expect(!SpoolSettingLimits.materials(amsID: 254).contains("TPU"))
        #expect(!SpoolSettingLimits.materials(amsID: 0).contains("TPU"))
    }

    @Test func `every offered material has a default range the bridge accepts`() {
        for material in SpoolSettingLimits.materials(amsID: 255) {
            let range = SpoolSettingLimits.initialRange(material: material, current: nil)
            #expect(SpoolSettingLimits.isValid(range, material: material), "\(material)")
        }
    }

    @Test func `ranges above the cap, too wide or too cold are refused`() {
        #expect(!SpoolSettingLimits.isValid(200...250, material: "PLA"))
        #expect(!SpoolSettingLimits.isValid(160...230, material: "PLA"))
        #expect(!SpoolSettingLimits.isValid(140...190, material: "PLA"))
        #expect(SpoolSettingLimits.isValid(190...240, material: "PLA"))
    }

    @Test func `a valid current range is kept, else the default is used`() {
        #expect(SpoolSettingLimits.initialRange(material: "PETG", current: 220...270) == 220...270)
        #expect(SpoolSettingLimits.initialRange(material: "PLA", current: 220...270) == 190...230)
    }

    @Test func `changing the material clamps the range under the new cap`() {
        #expect(SpoolSettingLimits.clamped(260...290, material: "PLA") == 240...240)
        #expect(SpoolSettingLimits.clamped(220...260, material: "PLA") == 220...240)
        #expect(SpoolSettingLimits.clamped(190...230, material: "ABS") == 190...230)
    }

    @Test func `the filament id is kept only when the material stays the same`() {
        let spool = AMSStatus.Spool(id: 1, material: "PETG", subBrand: nil, colorHex: nil, remainPercent: nil, trayInfoIdx: "GFG96")
        #expect(SpoolSettingLimits.infoIdx(material: "PETG", spool: spool) == "GFG96")
        #expect(SpoolSettingLimits.infoIdx(material: "PLA", spool: spool) == nil)
        #expect(SpoolSettingLimits.infoIdx(material: "PLA", spool: nil) == nil)
    }

    @Test func `colours become RRGGBBAA`() {
        #expect(SpoolSettingLimits.hex(red: 1, green: 0, blue: 0.5, alpha: 1) == "FF0080FF")
        #expect(SpoolSettingLimits.hex(red: 2, green: -1, blue: 0, alpha: 1) == "FF0000FF")
    }

    @Test func `stepper bounds keep lowest under highest and the span within 60`() {
        #expect(SpoolSettingLimits.lowestRange(highest: 260) == 200...260)
        #expect(SpoolSettingLimits.lowestRange(highest: 180) == 150...180)
        #expect(SpoolSettingLimits.highestRange(lowest: 190, material: "PLA") == 190...240)
        #expect(SpoolSettingLimits.highestRange(lowest: 220, material: "PC") == 220...280)
    }
}
