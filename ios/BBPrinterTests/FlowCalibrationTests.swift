import Foundation
import Testing
@testable import BBPrinter

struct FlowCalibrationTests {
    private let state = """
    {"print":{"nozzle_diameter":"0.4","ams":{"ams":[{"id":"0","info":"1103","tray":[
      {"id":"0","tray_type":"PETG","tray_info_idx":"GFG03","cali_idx":13},
      {"id":"1","tray_type":"PETG","tray_info_idx":"GFG96","cali_idx":-1},
      {"id":"3","tray_type":"PETG","tray_info_idx":"GFG02","cali_idx":13}]}]}},
     "pa_cali":{"filaments":[
      {"cali_idx":13,"name":"Matte rechts","k_value":"0.024","filament_id":"GFG03","extruder_id":0,"nozzle_diameter":"0.4"},
      {"cali_idx":13,"name":"Matte links","k_value":"0.030","filament_id":"GFG03","extruder_id":1,"nozzle_diameter":"0.4"},
      {"cali_idx":2,"name":"","k_value":0.02,"filament_id":"GFA00"},
      {"name":"no index"}]}}
    """

    private func status() throws -> PrinterStatus {
        PrinterStatus(state: try JSONDecoder().decode(JSONValue.self, from: Data(state.utf8)))
    }

    @Test func parsesTheTableAndSkipsRowsWithoutIndex() throws {
        let table = try status().calibrations
        #expect(table.count == 3)
        #expect(table[0].k == 0.024)
        #expect(table[0].extruder == 0)
    }

    @Test func matchesIndexFilamentAndExtruder() throws {
        let s = try status()
        let spool = try #require(s.ams.units.first?.slots.first)
        #expect(spool.caliIdx == 13)
        guard case .found(let right) = SpoolCalibration.of(spool, extruder: 0, nozzleDiameter: 0.4, table: s.calibrations) else {
            Issue.record("not found"); return
        }
        #expect(right.name == "Matte rechts")
        guard case .found(let left) = SpoolCalibration.of(spool, extruder: 1, nozzleDiameter: 0.4, table: s.calibrations) else {
            Issue.record("not found"); return
        }
        #expect(left.name == "Matte links")
        #expect(SpoolCalibration.found(right).text.hasSuffix("K 0.024"))
    }

    /// The index belongs to another filament (seen live): say so instead of naming it as this spool's calibration.
    @Test func sameIndexOtherFilamentIsFlagged() throws {
        let s = try status()
        let spool = try #require(s.ams.units.first?.slots.last)
        let result = SpoolCalibration.of(spool, extruder: 0, nozzleDiameter: 0.4, table: s.calibrations)
        guard case .otherFilament(let cal) = result else { Issue.record("\(String(describing: result))"); return }
        #expect(cal.filamentID == "GFG03")
        #expect(result?.text.contains("another filament") == true)
    }

    @Test func noCalibrationChosen() throws {
        let s = try status()
        let spool = try #require(s.ams.units.first?.slots.dropFirst().first)
        #expect(SpoolCalibration.of(spool, extruder: 0, nozzleDiameter: 0.4, table: s.calibrations) == SpoolCalibration.none)
    }

    @Test func emptySlotOrUnreportedIndexHasNothing() {
        let empty = AMSStatus.Spool(id: 0, material: nil, subBrand: nil, colorHex: nil, remainPercent: nil)
        #expect(SpoolCalibration.of(empty, extruder: 0, nozzleDiameter: nil, table: []) == nil)
        let unreported = AMSStatus.Spool(id: 0, material: "PLA", subBrand: nil, colorHex: nil, remainPercent: nil)
        #expect(SpoolCalibration.of(unreported, extruder: 0, nozzleDiameter: nil, table: []) == nil)
    }

    @Test func tableMissingStillShowsTheIndex() throws {
        let spool = try #require(try status().ams.units.first?.slots.first)
        #expect(SpoolCalibration.of(spool, extruder: 0, nozzleDiameter: 0.4, table: []) == .unknown(index: 13))
    }
}
