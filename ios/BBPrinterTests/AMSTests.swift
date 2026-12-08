import Foundation
import Testing
@testable import BBPrinter

@Suite struct AMSTests {
    /// Trimmed from a real H2D report: two AMS units, one empty slot, two external spools.
    private let report = """
    {"print":{
      "print_error":0,"hms":[],
      "device":{"extruder":{"state":2,"info":[
        {"id":0,"temp":16056565,"snow":65280},
        {"id":1,"temp":1638607,"snow":0}]}},
      "ams":{"ams":[
        {"id":"0","humidity":"4","humidity_raw":"24","temp":"27.5","dry_time":0,"tray":[
          {"id":"0","tray_type":"PETG","tray_sub_brands":"","tray_color":"000000FF","remain":-1},
          {"id":"1","tray_type":"PETG","tray_sub_brands":"","tray_color":"FFFFFFFF","remain":-1},
          {"id":"2","tray_type":"PETG","tray_sub_brands":"PETG Matte","tray_color":"FFFFFFFF","remain":92},
          {"id":"3","tray_type":"PETG","tray_sub_brands":"","tray_color":"161616FF","remain":-1}]},
        {"id":"1","humidity_raw":"17","temp":"24.4","dry_time":45,"tray":[
          {"id":"0","tray_type":"PETG","tray_sub_brands":"PETG HF","tray_color":"FFFFFFFF","remain":12},
          {"id":"1","tray_type":"PETG","tray_color":"B9D9EBFF","remain":66},
          {"id":"2","tray_type":"PETG","tray_color":"7F7E83FF","remain":34},
          {"id":"3","state":10}]}]},
      "vir_slot":[
        {"id":"255","tray_type":"PETG","tray_color":"000000FF","remain":0},
        {"id":"254","tray_type":"ABS","tray_color":"161616FF","remain":0}]}}
    """

    private func status() throws -> PrinterStatus {
        PrinterStatus(state: try JSONDecoder().decode(JSONValue.self, from: Data(report.utf8)))
    }

    @Test func `reads units, slots and environment`() throws {
        let ams = try status().ams
        #expect(ams.units.map(\.id) == [0, 1])
        #expect(ams.units[0].humidityPercent == 24 && ams.units[0].temperature == 27.5)
        #expect(ams.units[0].dryingMinutesLeft == nil)
        #expect(ams.units[1].dryingMinutesLeft == 45)
        #expect(ams.units[0].slots.count == 4)
    }

    @Test func `reads spool details and treats unknown remain and empty slots`() throws {
        let unit0 = try status().ams.units[0]
        #expect(unit0.slots[0].remainPercent == nil)
        #expect(unit0.slots[2].remainPercent == 92)
        #expect(unit0.slots[2].subBrand == "PETG Matte")
        #expect(unit0.slots[0].subBrand == nil)
        #expect(unit0.slots[3].colorHex == "161616FF")
        let empty = try status().ams.units[1].slots[3]
        #expect(empty.isEmpty && empty.colorHex == nil)
    }

    @Test func `external spools are ordered left (254) then right (255)`() throws {
        let ext = try status().ams.externalSpools
        #expect(ext.map(\.id) == [254, 255])
        #expect(ext[0].material == "ABS")
        #expect(ext[1].remainPercent == 0)
    }

    @Test func `active tray comes from the active extruder`() throws {
        // state 2: the right extruder (0) prints from the external spool (TPU can't go through the AMS);
        // the idle left extruder (1) still has AMS 1 slot 1 loaded.
        let s = try status()
        #expect(s.activeTray == TrayRef(amsID: 255, slot: 0))
        #expect(s.extruders.first { $0.id == 1 }?.loadedTray == TrayRef(amsID: 0, slot: 0))
    }

    @Test(arguments: [(0, TrayRef?.some(.init(amsID: 0, slot: 0))), (0x0102, .some(.init(amsID: 1, slot: 2))),
                      (0xFFFF, nil), (0xFEFF, nil), (0x01FF, nil), (0xFF00, .some(.init(amsID: 255, slot: 0))), (-1, nil)])
    func `decodes packed tray references`(packed: Int, expected: TrayRef?) {
        #expect(TrayRef(packed: packed) == expected)
    }

    @Test func `problem signature counts hms and print_error`() throws {
        let json = #"{"print":{"hms":[{"attr":1,"code":2}],"print_error":84033543}}"#
        let s = PrinterStatus(state: try JSONDecoder().decode(JSONValue.self, from: Data(json.utf8)))
        #expect(s.errorCount == 2)
        #expect(s.printError == 84033543)
        #expect(s.problemSignature == "2-84033543-false")
    }
}
