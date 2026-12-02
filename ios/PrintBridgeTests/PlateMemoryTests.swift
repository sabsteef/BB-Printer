import Foundation
import Testing
@testable import PrintBridge

extension PlateMemory {
    /// A fresh store per test, so remembered plates never leak between tests or into the app.
    static func isolated() -> PlateMemory {
        let name = "test.plate.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: name)!
        defaults.removePersistentDomain(forName: name)
        return PlateMemory(defaults: defaults)
    }
}

@Suite struct PlateMemoryTests {
    @Test func `learns the plate per marker and falls back to the last one`() {
        let memory = PlateMemory.isolated()
        #expect(memory.preferred(marker: "P0301") == nil)
        memory.remember(.superTack, marker: "P0301")
        memory.remember(.textured, marker: "P0102")
        #expect(memory.preferred(marker: "P0301") == .superTack)
        #expect(memory.preferred(marker: "P0102") == .textured)
        #expect(memory.preferred(marker: "P9999") == .textured) // unknown marker: last plate
        #expect(memory.preferred(marker: nil) == .textured)
    }

    @Test func `odd markers are not stored`() {
        let memory = PlateMemory.isolated()
        memory.remember(.cool, marker: "../x")
        memory.remember(.engineering, marker: String(repeating: "A", count: 40))
        #expect(memory.preferred(marker: "../x") == .engineering) // falls back to last, not a learned entry
    }

    @MainActor @Test func `the setup preselects the learned plate`() async {
        let memory = PlateMemory.isolated()
        memory.remember(.textured, marker: "P0301")
        let api = FakeSliceAPI()
        let json = #"{"print":{"gcode_state":"IDLE","nozzle_diameter":"0.4","device":{"plate":{"cur_id":"P0301"}},"ams":{"ams":[{"id":"0","info":"3","tray":[{"id":"0","tray_type":"PLA","tray_color":"FF0000FF","tray_info_idx":"GFA01"}]}]}}}"#
        api.snapshot = Snapshot(connected: true, state: try! JSONDecoder().decode(JSONValue.self, from: Data(json.utf8)))
        let model = SliceSetupModel(source: .input(id: "in1"), title: "t", plates: SliceFixtures.oneColour,
                                    gateway: FakeSliceGateway(api: api, canControl: true), plateMemory: memory)
        await model.load()
        #expect(model.plateMarker == "P0301")
        #expect(model.bedType == .textured)
    }
}
