import Foundation
import Testing
@testable import PrintBridge

private func sorted(_ data: Data) throws -> String {
    let object = try JSONSerialization.jsonObject(with: data)
    return String(decoding: try JSONSerialization.data(withJSONObject: object, options: [.sortedKeys]), as: UTF8.self)
}

private func unit(type: Int?, materials: [String?]) -> AMSStatus.Unit {
    let slots = materials.enumerated().map { index, material in
        AMSStatus.Spool(id: index, material: material, subBrand: nil, colorHex: nil, remainPercent: nil,
                        state: material == nil ? 10 : nil)
    }
    return AMSStatus.Unit(id: 0, humidityPercent: nil, temperature: nil, dryingMinutesLeft: nil, slots: slots, typeCode: type)
}

@Suite struct AMSActionEncodingTests {
    @Test func `load encodes ids and optional extruder`() throws {
        #expect(try sorted(AMSAction.Load(amsID: 0, slotID: 2).body())
                == #"{"action":"ams_load","params":{"ams_id":0,"slot_id":2}}"#)
        #expect(try sorted(AMSAction.Load(amsID: 254, slotID: 0, extruder: 1).body())
                == #"{"action":"ams_load","params":{"ams_id":254,"extruder":1,"slot_id":0}}"#)
    }

    @Test func `unload, dry start and dry stop encode wire names`() throws {
        #expect(try sorted(AMSAction.Unload(amsID: 1).body()) == #"{"action":"ams_unload","params":{"ams_id":1}}"#)
        #expect(try sorted(AMSAction.DryStart(amsID: 128, filament: "PETG", tempC: 65, hours: 8).body())
                == #"{"action":"ams_dry_start","params":{"ams_id":128,"filament":"PETG","hours":8,"temp_c":65}}"#)
        #expect(try sorted(AMSAction.DryStop(amsID: 0).body()) == #"{"action":"ams_dry_stop","params":{"ams_id":0}}"#)
    }

    @Test(arguments: [(255, 0), (254, 1)])
    func `external spools map to their extruder`(id: Int, extruder: Int) {
        #expect(AMSAction.Load.extruder(forExternal: id) == extruder)
    }

    @Test func `AMS units have no explicit extruder`() {
        #expect(AMSAction.Load.extruder(forExternal: 0) == nil)
        #expect(AMSAction.Load.extruder(forExternal: 128) == nil)
    }
}

@Suite struct AMSUnitTypeTests {
    @Test func `reads the unit type from the info nibble`() throws {
        let json = #"{"print":{"ams":{"ams":[{"id":"0","info":"2103","tray":[]},{"id":"128","info":"1004","tray":[]},{"id":"1","tray":[]}]}}}"#
        let status = PrinterStatus(state: try JSONDecoder().decode(JSONValue.self, from: Data(json.utf8)))
        #expect(status.ams.units.map(\.typeCode) == [3, 4, nil])
    }

    @Test(arguments: [(3, "AMS 2 Pro"), (4, "AMS HT"), (1, "AMS"), (2, "AMS lite")])
    func `names the model`(code: Int, name: String) {
        #expect(AMSNaming.model(typeCode: code) == name)
    }

    @Test func `titles keep regular numbering and number several HT units`() {
        let a = AMSStatus.Unit(id: 0, humidityPercent: nil, temperature: nil, dryingMinutesLeft: nil, slots: [])
        let h1 = AMSStatus.Unit(id: 128, humidityPercent: nil, temperature: nil, dryingMinutesLeft: nil, slots: [])
        let h2 = AMSStatus.Unit(id: 129, humidityPercent: nil, temperature: nil, dryingMinutesLeft: nil, slots: [])
        #expect(AMSNaming.title(for: a, in: [a, h1]) == "AMS 1")
        #expect(AMSNaming.title(for: h1, in: [a, h1]) == "AMS HT")
        #expect(AMSNaming.title(for: h2, in: [h1, h2]) == "AMS HT 2")
    }
}

@Suite struct DryingLimitsTests {
    @Test func `a unit without a dryer type cannot dry`() {
        #expect(!DryingLimits(unit: unit(type: 2, materials: ["PLA"])).isDryingCapable)
        #expect(!DryingLimits(unit: unit(type: nil, materials: [])).isDryingCapable)
        #expect(DryingLimits(unit: unit(type: 2, materials: [])).issue(filament: "PLA", temp: 45) == .notDryingCapable)
    }

    @Test func `temperature is capped by unit, filament and loaded material`() {
        let pro = DryingLimits(unit: unit(type: 3, materials: [nil, nil]))
        #expect(pro.maxTemp(for: "PC") == 65)
        #expect(pro.maxTemp(for: "PLA") == 55)
        let ht = DryingLimits(unit: unit(type: 4, materials: ["PA"]))
        #expect(ht.maxTemp(for: "PA") == 85)
        let mixed = DryingLimits(unit: unit(type: 4, materials: ["PLA Matte"]))
        #expect(mixed.maxTemp(for: "PLA") == 55)
    }

    @Test func `a hotter filament than the loaded material is a mismatch`() {
        let limits = DryingLimits(unit: unit(type: 4, materials: ["PLA", "PETG"]))
        #expect(limits.issue(filament: "ABS", temp: 55) == .materialMismatch(loaded: "PLA"))
        #expect(limits.issue(filament: "PLA", temp: 55) == nil)
        #expect(limits.issue(filament: "PLA", temp: 60) == .tempTooHigh(max: 55))
        #expect(limits.suggestedFilament == "PLA")
    }

    @Test func `an unlisted loaded material blocks drying`() {
        let limits = DryingLimits(unit: unit(type: 3, materials: ["WEIRD", nil, nil, nil]))
        #expect(limits.issue(filament: "PLA", temp: 45) == .loadedMaterialUnknown)
    }

    @Test func `an occupied slot without a material blocks drying`() {
        var slots = unit(type: 3, materials: ["PLA", nil, nil, nil]).slots
        slots[1] = AMSStatus.Spool(id: 1, material: nil, subBrand: nil, colorHex: nil, remainPercent: nil, state: 3)
        let u = AMSStatus.Unit(id: 0, humidityPercent: nil, temperature: nil, dryingMinutesLeft: nil, slots: slots, typeCode: 3)
        #expect(DryingLimits(unit: u).issue(filament: "PLA", temp: 45) == .loadedMaterialUnknown)
    }

    @Test func `a short tray list or a slot without presence signal is incomplete`() {
        #expect(DryingLimits(unit: unit(type: 3, materials: ["PLA", "PLA"])).issue(filament: "PLA", temp: 45) == .stateIncomplete)
        var slots = unit(type: 4, materials: [nil]).slots
        slots[0] = AMSStatus.Spool(id: 0, material: nil, subBrand: nil, colorHex: nil, remainPercent: nil)
        let u = AMSStatus.Unit(id: 128, humidityPercent: nil, temperature: nil, dryingMinutesLeft: nil, slots: slots, typeCode: 4)
        #expect(DryingLimits(unit: u).issue(filament: "PLA", temp: 45) == .stateIncomplete)
    }

    @Test func `empty unit suggests PLA and defaults to its cap`() {
        let limits = DryingLimits(unit: unit(type: 3, materials: [nil, nil, nil, nil]))
        #expect(limits.suggestedFilament == "PLA")
        #expect(limits.defaultTemp(for: "PLA") == 55)
        #expect(limits.defaultTemp(for: "PETG") == 65)
    }

    @Test func `filament list matches the bridge allow-list`() {
        #expect(DryingLimits.filaments.count == 19)
        #expect(DryingLimits.filaments.contains("PPS-CF"))
    }
}

@Suite struct AMSAvailabilityTests {
    private func make(_ job: PrinterStatus.JobState, trusted: Bool = true, online: Bool = true, busy: Bool = false) -> AMSAvailability {
        AMSAvailability(deviceTrusted: trusted, printerOnline: online, isBusy: busy, jobState: job)
    }

    @Test func `idle allows everything`() {
        #expect(make(.idle) == AMSAvailability(deviceTrusted: true, printerOnline: true, isBusy: false, jobState: .finished))
        #expect(make(.idle).filament && make(.idle).dryStart && make(.idle).dryStop)
    }

    @Test func `a running print blocks filament and drying but not stopping the dryer`() {
        let a = make(.running)
        #expect(!a.filament && !a.dryStart && a.dryStop)
    }

    @Test func `a paused print allows filament changes only`() {
        let a = make(.paused)
        #expect(a.filament && !a.dryStart)
    }

    @Test func `untrusted, offline or busy disables all`() {
        for a in [make(.idle, trusted: false), make(.idle, online: false), make(.idle, busy: true)] {
            #expect(!a.filament && !a.dryStart && !a.dryStop)
        }
    }
}

@Suite struct RefusalTextTests {
    @Test(arguments: [
        "printer_state_unknown", "printer_busy", "printer_offline", "state_stale", "state_incomplete", "no_ams_error",
        "ams_unit_unknown", "ams_slot_unknown", "ams_slot_empty", "ams_tray_in_use", "ams_not_drying_capable",
        "drying_temp_exceeds_unit", "drying_temp_exceeds_loaded_material", "drying_material_mismatch",
        "loaded_material_unknown", "unit_type_mismatch", "dry_start_throttled", "extruder_mismatch",
        "material_not_allowed_here", "printer_not_paused", "message_not_active", "action_not_allowed",
        "needs_print_error", "no_active_job",
    ])
    func `every bridge reason has localised text`(reason: String) {
        let text = RefusalText.text(for: BridgeError.preconditionFailed(code: reason, message: "english"))
        #expect(!text.contains(reason) && !text.contains("english") && text.hasSuffix("."))
    }

    @Test func `unknown reason falls back and names the code`() {
        #expect(RefusalText.text(for: BridgeError.preconditionFailed(code: "new_reason", message: "x")).contains("new_reason"))
    }

    @Test func `stale buttons and partial dismiss get their own text`() {
        #expect(RefusalText.text(for: BridgeError.notFound) == "This message is no longer active.")
        let body = Data(#"{"error":"x","code":"partial_result","reason":"partial_hms_close_error_dialog"}"#.utf8)
        let error = BridgeError.from(status: 502, body: body)
        #expect(error == .partialResult)
        #expect(RefusalText.text(for: error) == RefusalText.partial)
    }

    @Test func `other errors keep their own description`() {
        #expect(RefusalText.text(for: BridgeError.tooManyRequests) == BridgeError.tooManyRequests.localizedDescription)
    }
}

@Suite struct AMSSpoolSelectionTests {
    // Live values: unit 0 info 51001101 (left), unit 1 info 50001003 (right).
    private func ams() -> AMSStatus {
        let json = #"""
        {"ams":{"ams":[
          {"id":"0","info":"51001101","tray":[{"id":"0","tray_type":"PETG","state":11},{"id":"1","state":10}]},
          {"id":"1","info":"50001003","tray":[{"id":"0","tray_type":"PLA","state":11}]}]},
         "vir_slot":[{"id":"254"},{"id":"255","tray_type":"PETG"}]}
        """#
        return AMSStatus(print: try! JSONDecoder().decode(JSONValue.self, from: Data(json.utf8)))
    }

    @Test func `extruder follows the spool's unit or external side`() {
        let a = ams()
        #expect(AMSSpoolSelection.extruder(for: AMSSlotRef(amsID: 0, slot: 0), in: a) == 1)
        #expect(AMSSpoolSelection.extruder(for: AMSSlotRef(amsID: 1, slot: 0), in: a) == 0)
        #expect(AMSSpoolSelection.extruder(for: AMSSlotRef(amsID: 254, slot: 0), in: a) == 1)
        #expect(AMSSpoolSelection.extruder(for: AMSSlotRef(amsID: 255, slot: 0), in: a) == 0)
    }

    @Test func `nothing selected disables load and unload`() {
        let a = ams()
        #expect(!AMSSpoolSelection.canLoad(nil, in: a) && !AMSSpoolSelection.canUnload(nil, in: a))
        #expect(AMSSpoolSelection.loadLabel(nil, in: a) == "Load" && AMSSpoolSelection.unloadLabel(nil, in: a) == "Unload")
    }

    @Test func `empty spool can be selected for unload but not loaded`() {
        let a = ams(), empty = AMSSlotRef(amsID: 0, slot: 1)
        #expect(!AMSSpoolSelection.canLoad(empty, in: a))
        #expect(AMSSpoolSelection.canUnload(empty, in: a))
    }

    @Test func `labels and titles name slot and nozzle side`() {
        let a = ams(), a1 = AMSSlotRef(amsID: 0, slot: 0)
        #expect(AMSSpoolSelection.loadLabel(a1, in: a) == "Load A1")
        #expect(AMSSpoolSelection.unloadLabel(a1, in: a) == "Unload (left)")
        #expect(AMSSpoolSelection.loadTitle(a1, in: a) == "Load A1 into the left nozzle?")
        #expect(AMSSpoolSelection.unloadLabel(AMSSlotRef(amsID: 1, slot: 0), in: a) == "Unload (right)")
    }

    @Test func `a vanished selection is dropped`() {
        #expect(AMSSpoolSelection.resolve(AMSSlotRef(amsID: 3, slot: 0), in: ams()) == nil)
    }

    @Test func `requests carry the extruder explicitly`() throws {
        #expect(try sorted(AMSAction.Unload(amsID: 0, extruder: 1).body())
                == #"{"action":"ams_unload","params":{"ams_id":0,"extruder":1}}"#)
        #expect(try sorted(AMSAction.Load(amsID: 1, slotID: 0, extruder: 0).body())
                == #"{"action":"ams_load","params":{"ams_id":1,"extruder":0,"slot_id":0}}"#)
    }
}
