import Foundation
import Testing
@testable import PrintBridge

/// Shape of the live `GET /api/v1/slicer/presets` response (bridge 2026-11-30): nozzle as text, extra fields.
@Suite struct SlicePresetsWireTests {
    private let live = #"""
    {"presets":[
     {"id":"p-h2d04-020-standard","kind":"process","name":"0.20mm Standard @BBL H2D","nozzle":"0.4","layer_height":0.2,"quality":"Standard","default":true},
     {"id":"f-h2d08-abs","kind":"filament","name":"Bambu ABS @BBL H2D 0.8 nozzle","nozzle":"0.8","filament_type":"ABS","filament_id":"GFB00","bed_types_ok":["eng_plate","hot_plate","textured_plate"]}
    ],"bed_types":["cool_plate","eng_plate","hot_plate","textured_plate"],"engines":["bs","orca"],"available":true}
    """#

    @Test func decodesLiveResponse() throws {
        let p = try JSONDecoder().decode(SlicerPresets.self, from: Data(live.utf8))
        #expect(p.processes.first?.nozzle == 0.4)
        #expect(p.processes.first?.isDefault == true)
        #expect(p.filaments.first?.nozzle == 0.8)
        #expect(p.filaments.first?.filamentID == "GFB00")
        #expect(p.bedTypes.count == 4)
    }

    @Test func numericNozzleStillDecodes() throws {
        let json = #"{"presets":[{"id":"x","kind":"process","name":"x","nozzle":0.4,"layer_height":"0.2"}]}"#
        let p = try JSONDecoder().decode(SlicerPresets.self, from: Data(json.utf8))
        #expect(p.presets.first?.nozzle == 0.4)
        #expect(p.presets.first?.layerHeight == 0.2)
    }
}
