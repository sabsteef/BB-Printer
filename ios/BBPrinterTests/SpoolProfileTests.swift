import Foundation
import Testing
@testable import BBPrinter

struct SpoolProfileTests {
    private let presets: [SlicerPreset] = [
        SlicerPreset(id: "a", kind: .filament, name: "Bambu PETG HF @BBL H2D 0.4 nozzle", nozzle: 0.4, filamentType: "PETG", filamentID: "GFG02", tempMin: 230, tempMax: 270),
        SlicerPreset(id: "b", kind: .filament, name: "Bambu PETG HF @BBL H2D 0.8 nozzle", nozzle: 0.8, filamentType: "PETG", filamentID: "GFG02", tempMin: 230, tempMax: 270),
        SlicerPreset(id: "c", kind: .filament, name: "Generic PETG HF @BBL H2D", filamentType: "PETG", filamentID: "GFG96", tempMin: 220, tempMax: 270),
        SlicerPreset(id: "d", kind: .filament, name: "Bambu PLA Tough+ @BBL H2D", filamentType: "PLA", filamentID: "GFA10", tempMin: 220, tempMax: 250),
        SlicerPreset(id: "e", kind: .process, name: "0.20mm Standard @BBL H2D"),
    ]

    @Test func profilesOfAMaterialAreUniqueAndGenericFirst() {
        let petg = SpoolSettingLimits.profiles(material: "PETG", presets: presets)
        #expect(petg.map(\.name) == ["Generic PETG HF", "Bambu PETG HF"])
        #expect(petg.last?.range == 230...270)
        #expect(SpoolSettingLimits.profiles(material: "ABS", presets: presets).isEmpty)
    }

    /// A profile's band is kept inside what the bridge accepts for the material (PLA at most 240).
    @Test func profileRangeIsClampedToTheMaterialCap() throws {
        let tough = try #require(SpoolSettingLimits.profiles(material: "PLA", presets: presets).first)
        #expect(SpoolSettingLimits.range(for: tough, material: "PLA") == 220...240)
    }

    @Test func catalogNamesAChiplessBambuSpool() {
        var spool = AMSStatus.Spool(id: 0, material: "PETG", subBrand: nil, colorHex: "FFFFFFFF", remainPercent: nil)
        spool.trayInfoIdx = "GFG02"
        #expect(FilamentName.full(spool) == "PETG")
        #expect(FilamentName.full(spool, catalog: SpoolSettingLimits.catalog(presets)) == "Bambu PETG HF")
    }

    @Test func presetTemperaturesDecode() throws {
        let json = #"{"presets":[{"id":"x","kind":"filament","name":"Bambu PETG HF @BBL H2D","filament_type":"PETG","filament_id":"GFG02","temp_min":230,"temp_max":"270"}]}"#
        let decoded = try JSONDecoder().decode(SlicerPresets.self, from: Data(json.utf8))
        #expect(decoded.filaments.first?.tempMin == 230)
        #expect(decoded.filaments.first?.tempMax == 270)
    }
}
