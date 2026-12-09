import Testing
@testable import BBPrinter

struct FilamentNameTests {
    private func spool(_ material: String?, line: String? = nil, id: String? = nil, chip: Bool = false,
                       range: ClosedRange<Int>? = nil) -> AMSStatus.Spool {
        var s = AMSStatus.Spool(id: 0, material: material, subBrand: line, colorHex: "FFFFFFFF", remainPercent: nil)
        s.trayInfoIdx = id
        s.hasTag = chip
        s.nozzleRange = range
        return s
    }

    @Test func chipSpoolShowsItsOwnLine() {
        let s = spool("PETG", line: "PETG Matte", id: "GFG03", chip: true, range: 230...260)
        #expect(FilamentName.full(s) == "PETG Matte")
        #expect(FilamentName.short(s) == "PETG Matte")
        #expect(FilamentName.details(s).hasSuffix("230–260 °C · GFG03"))
    }

    @Test func spoolWithoutChipShowsTheGenericProfile() {
        let s = spool("PETG", id: "GFG96", range: 220...270)
        #expect(FilamentName.full(s) == "Generic PETG HF")
        #expect(FilamentName.short(s) == "PETG")
    }

    @Test func unknownIdFallsBackToTheMaterial() {
        #expect(FilamentName.full(spool("PLA", id: "XYZ")) == "PLA")
    }

    @Test func emptySlotHasNoName() {
        #expect(FilamentName.full(spool(nil)) == nil)
        #expect(FilamentName.short(spool(nil)) == nil)
    }

    /// The generic ids the bridge sets on a spool without a chip (ams_slot_set) all have a name.
    @Test func bridgeDefaultIdsHaveNames() {
        for id in ["GFL99", "GFL98", "GFG99", "GFG98", "GFB99", "GFB98", "GFC99", "GFN99", "GFN98", "GFT98", "GFU99", "GFS99", "GFS97", "GFS98"] {
            #expect(FilamentName.generic[id] != nil, "\(id)")
        }
    }
}

struct PrintTrayNameTests {
    @Test func trayNamesItsExactFilamentAndColour() {
        let matte = PrintTray(key: TrayKey(amsID: 0, slotID: 0), label: "A1", material: "PETG", subBrand: "PETG Matte", colorHex: "FFFFFFFF")
        #expect(matte.filamentName() == "PETG Matte")
        #expect(matte.colourName != nil)
        let chipless = PrintTray(key: TrayKey(amsID: 0, slotID: 1), label: "A2", material: "PETG", subBrand: "", colorHex: nil, trayInfoIdx: "GFG02")
        #expect(chipless.filamentName() == "PETG")
        #expect(chipless.filamentName(catalog: ["GFG02": "Bambu PETG HF"]) == "Bambu PETG HF")
        #expect(chipless.colourName == nil)
        let empty = PrintTray(key: TrayKey(amsID: 0, slotID: 2), label: "A3", material: nil, subBrand: nil, colorHex: nil)
        #expect(empty.filamentName() == nil && empty.colourName == nil)
    }
}
