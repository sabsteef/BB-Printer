import Foundation
import Testing
@testable import PrintBridge

/// A filament that is not allowed on the default plate moves the plate along, unless the user picked one.
@MainActor @Suite struct SliceBedFitTests {
    private func model() async -> SliceSetupModel {
        let api = FakeSliceAPI()
        api.presets = SlicerPresets(presets: [
            SlicerPreset(id: "p-020", kind: .process, name: "0.20mm Standard", nozzle: 0.4, layerHeight: 0.2, isDefault: true),
            SlicerPreset(id: "f-petg", kind: .filament, name: "Bambu PETG Basic", filamentType: "PETG", filamentID: "GFG00",
                         isDefault: true, bedTypesOK: ["textured_plate"]),
        ], bedTypes: [.cool, .textured])
        let m = SliceSetupModel(source: .input(id: "in1"), title: "t",
                                plates: [SlicePlate(index: 1, colours: [SliceColour(type: "PETG", color: "00FF00")])],
                                gateway: FakeSliceGateway(api: api, canControl: true), plateMemory: .isolated())
        await m.load()
        return m
    }

    @Test func `plate follows the filament`() async {
        let m = await model()
        #expect(m.bedType == .textured)
        #expect(m.canSlice)
    }

    @Test func `a plate the filament cannot use blocks slicing`() async {
        let m = await model()
        m.setBedType(.cool)
        #expect(m.bedType == .cool)
        #expect(m.disabledReason?.contains("Bambu PETG Basic") == true)
    }

    @Test func `invalid request shows the bridge reason`() {
        let advice = SliceText.advice(for: SliceFailure(code: "invalid_request", message: "the model has no plate 3"))
        #expect(advice.text == "the model has no plate 3")
    }
}

/// The bridge refuses a filament preset made for another nozzle; the automatic pick follows the nozzle.
@MainActor @Suite struct SlicePresetNozzleTests {
    @Test func `filament preset matches the mounted nozzle`() async {
        let api = FakeSliceAPI()
        api.presets = SlicerPresets(presets: [
            SlicerPreset(id: "p-020", kind: .process, name: "0.20mm Standard", nozzle: 0.4, layerHeight: 0.2, isDefault: true),
            SlicerPreset(id: "f08-matte", kind: .filament, name: "Bambu PLA Matte 0.8", nozzle: 0.8, filamentType: "PLA", filamentID: "GFA01"),
            SlicerPreset(id: "f04-matte", kind: .filament, name: "Bambu PLA Matte", nozzle: 0.4, filamentType: "PLA", filamentID: "GFA01"),
        ], bedTypes: [.cool, .textured])
        let m = SliceSetupModel(source: .input(id: "in1"), title: "t", plates: SliceFixtures.oneColour,
                                gateway: FakeSliceGateway(api: api, canControl: true), plateMemory: .isolated())
        await m.load()
        #expect(m.rows.first?.presetID == "f04-matte")
        #expect(m.rows.first.map { m.presetOptions(for: $0).map(\.id) } == ["f04-matte"])
    }
}

@Suite struct SliceUploadTextTests {
    @Test func `missing storage gets its own advice`() {
        let advice = SliceText.advice(for: SliceFailure(code: "upload_failed", message: "no storage inserted in the printer"))
        #expect(advice.text.contains("SD"))
        #expect(advice.action == .retry)
    }
}

@Suite struct FilamentMetaExtruderTests {
    @Test func `missing extruder decodes as unknown`() throws {
        let json = #"{"id":1,"type":"PLA","color":"FF0000"}"#
        let meta = try JSONDecoder().decode(FilamentMeta.self, from: Data(json.utf8))
        #expect(meta.extruder == -1)
    }
}

@Suite struct SliceStorageTests {
    @Test func `slice result carries the storage it was put in`() throws {
        let json = #"{"upload_id":"u","name":"a.gcode.3mf","size":5,"extruders":[0],"storage":"emmc"}"#
        let r = try JSONDecoder().decode(SliceResult.self, from: Data(json.utf8))
        #expect(r.storage == .emmc)
        let old = try JSONDecoder().decode(SliceResult.self, from: Data(#"{"name":"a","size":1}"#.utf8))
        #expect(old.storage == .usb)
    }
}

@Suite struct FileStorageDeleteTests {
    @Test func `internal storage files cannot be deleted`() {
        #expect(FileStorage.usb.canDelete)
        #expect(!FileStorage.emmc.canDelete)
    }
}
