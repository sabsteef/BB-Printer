import Foundation
import Testing
@testable import BBPrinter

// MARK: - Fakes and fixtures

nonisolated final class FakeSliceAPI: SliceAPI, @unchecked Sendable {
    private let lock = NSLock()
    var presets = SliceFixtures.presets
    var snapshot = SliceFixtures.snapshot
    var createResults: [Result<SliceCreated, any Error>] = [.success(SliceCreated(id: "s1"))]
    var statuses: [Result<SliceStatus, any Error>] = []
    var cancelResult: Result<Void, any Error> = .success(())
    var uploads: [Result<SliceInput, any Error>] = []
    private(set) var created: [(request: SliceRequest, key: String)] = []
    private(set) var cancelled: [String] = []
    private(set) var statusCalls = 0

    func slicerPresets() async throws -> SlicerPresets { presets }
    func printerSnapshot() async throws -> Snapshot { snapshot }

    func uploadSliceInput(fileURL: URL, name: String, progress: @escaping @Sendable (Double) -> Void) async throws -> SliceInput {
        progress(0.5)
        return try lock.withLock { try (uploads.isEmpty ? .failure(BridgeError.invalidResponse) : uploads.removeFirst()).get() }
    }

    func createSlice(_ request: SliceRequest, idempotencyKey: String) async throws -> SliceCreated {
        try lock.withLock {
            created.append((request, idempotencyKey))
            let first = createResults[0]
            if createResults.count > 1 { createResults.removeFirst() }
            return try first.get()
        }
    }

    func sliceStatus(id: String) async throws -> SliceStatus {
        try lock.withLock {
            statusCalls += 1
            guard let first = statuses.first else { throw BridgeError.server(status: 599, message: "unscripted") }
            if statuses.count > 1 { statuses.removeFirst() }
            return try first.get()
        }
    }

    func cancelSlice(id: String) async throws {
        lock.withLock { cancelled.append(id) }
        try cancelResult.get()
    }
}

struct FakeSliceGateway: SliceGateway {
    let api: FakeSliceAPI
    var canControl = true
    func requestLogin() {}
    func call<T>(_ work: (any SliceAPI) async throws -> T) async throws -> T { try await work(api) }
}

nonisolated enum SliceFixtures {
    static let presets = SlicerPresets(presets: [
        SlicerPreset(id: "p-020", kind: .process, name: "0.20mm Standard", nozzle: 0.4, layerHeight: 0.2, isDefault: true),
        SlicerPreset(id: "p-012", kind: .process, name: "0.12mm Fine", nozzle: 0.4, layerHeight: 0.12),
        SlicerPreset(id: "p-040", kind: .process, name: "0.40mm Standard", nozzle: 0.8, layerHeight: 0.4, isDefault: true),
        SlicerPreset(id: "f-pla", kind: .filament, name: "Bambu PLA Basic", filamentType: "PLA", filamentID: "GFA00", isDefault: true),
        SlicerPreset(id: "f-matte", kind: .filament, name: "Bambu PLA Matte", filamentType: "PLA", filamentID: "GFA01"),
        SlicerPreset(id: "f-petg", kind: .filament, name: "Bambu PETG Basic", filamentType: "PETG", filamentID: "GFG00", isDefault: true),
        SlicerPreset(id: "f-tpu", kind: .filament, name: "Bambu TPU 95A HF", filamentType: "TPU", filamentID: "GFU01", externalOnly: true),
    ], bedTypes: [.cool, .textured])

    /// A1 red PLA (GFA01), A2 green PETG, A3 empty; external right black PLA, external left white TPU. Nozzle 0.4.
    static let snapshot: Snapshot = {
        let json = """
        {"print":{"gcode_state":"IDLE","print_error":0,"hms":[],"nozzle_diameter":"0.4",
          "ams":{"ams":[{"id":"0","info":"3","tray":[
            {"id":"0","tray_type":"PLA","tray_color":"FF0000FF","tray_info_idx":"GFA01"},
            {"id":"1","tray_type":"PETG","tray_color":"00FF00FF","tray_info_idx":"GFG00"},
            {"id":"2","state":10}]}]},
          "vir_slot":[{"id":"255","tray_type":"PLA","tray_color":"000000FF"},{"id":"254","tray_type":"TPU","tray_color":"FFFFFFFF"}]}}
        """
        return Snapshot(connected: true, state: try! JSONDecoder().decode(JSONValue.self, from: Data(json.utf8)))
    }()

    static let oneColour = [SlicePlate(index: 1, colours: [SliceColour(type: "PLA", color: "FF0000")])]
    static let twoColours = [SlicePlate(index: 1, colours: [SliceColour(type: "PLA", color: "FF0000"), SliceColour(type: "PETG", color: "00FF00")]),
                             SlicePlate(index: 2, colours: [SliceColour(type: "PLA", color: "0000FF")])]
}

@MainActor private func setup(plates: [SlicePlate] = SliceFixtures.oneColour, api: FakeSliceAPI = FakeSliceAPI(),
                              canControl: Bool = true, keys: [String] = ["k1", "k2", "k3"]) async -> (SliceSetupModel, FakeSliceAPI) {
    var remaining = keys
    let model = SliceSetupModel(source: .input(id: "in1"), title: "benchy", plates: plates,
                                gateway: FakeSliceGateway(api: api, canControl: canControl),
                                makeKey: { remaining.isEmpty ? "fallback" : remaining.removeFirst() },
                                plateMemory: .isolated())
    await model.load()
    return (model, api)
}

private func jsonObject(_ value: some Encodable) throws -> [String: Any] {
    try #require(try JSONSerialization.jsonObject(with: JSONEncoder().encode(value)) as? [String: Any])
}

// MARK: - Wire types

@Suite struct SliceWireTests {
    @Test func `presets decode and drop unknown bed types`() throws {
        let json = #"{"presets":[{"id":"a","kind":"process","name":"0.20mm","nozzle":0.4,"layer_height":0.2,"default":true},{"id":"b","kind":"filament","name":"TPU","filament_type":"TPU","filament_id":"GFU01","external_only":true},{"id":"c","kind":"other","name":"x"}],"bed_types":["cool_plate","weird_plate"]}"#
        let presets = try JSONDecoder().decode(SlicerPresets.self, from: Data(json.utf8))
        #expect(presets.processes.map(\.id) == ["a"])
        #expect(presets.filaments.first?.externalOnly == true)
        #expect(presets.filaments.first?.filamentID == "GFU01")
        #expect(presets.bedTypes == [.cool])
        #expect(presets.presets.last?.kind == nil)
    }

    @Test func `presets tolerate null and missing lists`() throws {
        let presets = try JSONDecoder().decode(SlicerPresets.self, from: Data(#"{"presets":null}"#.utf8))
        #expect(presets.presets.isEmpty)
        #expect(presets.bedTypes == PrintBedType.allCases)
    }

    @Test func `input decodes plates and colours`() throws {
        let json = #"{"input_id":"abc","name":"x.3mf","plates":[{"index":1,"filaments":[{"type":"PLA","color":"FF0000"}]},{"index":2}]}"#
        let input = try JSONDecoder().decode(SliceInput.self, from: Data(json.utf8))
        #expect(input.id == "abc")
        #expect(input.plates.count == 2)
        #expect(input.plates[0].colours == [SliceColour(type: "PLA", color: "FF0000")])
        #expect(input.plates[1].colours.isEmpty)
    }

    @Test func `status decodes done, failed and unknown states`() throws {
        let done = try JSONDecoder().decode(SliceStatus.self, from: Data(#"{"slice_id":"s","state":"done","elapsed_s":42,"engine":"bs","result":{"upload_id":"u","name":"a-h2d0.4.gcode.3mf","size":9}}"#.utf8))
        #expect(done.state == .done)
        #expect(done.elapsedSeconds == 42)
        #expect(done.result == SliceResult(uploadID: "u", name: "a-h2d0.4.gcode.3mf", size: 9))
        let failed = try JSONDecoder().decode(SliceStatus.self, from: Data(#"{"slice_id":"s","state":"failed","error":{"code":"unprintable_area"}}"#.utf8))
        #expect(failed.error?.code == "unprintable_area")
        let future = try JSONDecoder().decode(SliceStatus.self, from: Data(#"{"slice_id":"s","state":"compacting"}"#.utf8))
        #expect(future.state == .unknown)
        #expect(!future.state.isTerminal)
    }

    @Test func `create request uses the contract field names`() throws {
        let request = SliceRequest(source: .makerWorld(instanceID: 77), plate: 2, processID: "p", bedType: .textured,
                                   filaments: [SliceFilamentChoice(index: 1, presetID: "f", tray: .init(amsID: 0, slotID: 1))])
        let object = try jsonObject(request)
        #expect(Set(object.keys) == ["source", "plate", "process_id", "bed_type", "filaments"])
        #expect(object["bed_type"] as? String == "textured_plate")
        let source = try #require(object["source"] as? [String: Any])
        #expect(source["type"] as? String == "makerworld")
        #expect(source["instance_id"] as? Int == 77)
        let filament = try #require((object["filaments"] as? [[String: Any]])?.first)
        #expect(Set(filament.keys) == ["index", "preset_id", "tray"])
        #expect(Set((filament["tray"] as? [String: Any] ?? [:]).keys) == ["ams_id", "slot_id"])
        let input = try jsonObject(SliceRequest(source: .input(id: "in"), plate: 1, processID: "p", bedType: .cool, filaments: []))
        #expect((input["source"] as? [String: Any])?["input_id"] as? String == "in")
    }

    @Test func `info reports the slicer flag`() throws {
        let on = try JSONDecoder().decode(BridgeInfo.self, from: Data(#"{"login_methods":[],"device_trusted":true,"slicer":true}"#.utf8))
        let old = try JSONDecoder().decode(BridgeInfo.self, from: Data(#"{"login_methods":[],"device_trusted":true}"#.utf8))
        #expect(on.slicer == true)
        #expect(old.slicer == nil)
    }

    private func response(_ status: Int) -> HTTPURLResponse {
        HTTPURLResponse(url: URL(string: "https://bridge.example/api/v1/slices")!, statusCode: status, httpVersion: nil, headerFields: nil)!
    }

    @Test func `slicer codes become failures and generic ones stay bridge errors`() {
        func code(_ status: Int, _ body: String) -> Error? {
            do { try BridgeClient.checkSlice(response(status), body: Data(body.utf8)); return nil } catch { return error }
        }
        #expect(code(409, #"{"error":"busy","code":"slicer_busy"}"#) as? SliceFailure == SliceFailure(code: "slicer_busy"))
        #expect(code(409, "") as? SliceFailure == SliceFailure(code: "slicer_busy"))
        #expect(code(507, "") as? SliceFailure == SliceFailure(code: "disk_full"))
        #expect(code(503, #"{"error":"x","code":"slicer_unavailable"}"#) as? SliceFailure == SliceFailure(code: "slicer_unavailable"))
        #expect(code(401, #"{"error":"x","code":"login_required"}"#) as? BridgeError == .loginRequired)
        #expect(code(429, "") as? BridgeError == .tooManyRequests)
        #expect(code(202, "") == nil)
    }

    @Test func `status request keeps the id as one path segment`() {
        let client = BridgeClient(config: BridgeConfig(baseURL: URL(string: "https://bridge.example")!, accessClientID: "", accessClientSecret: "", token: "t"))
        let request = client.sliceRequest(id: "a/b?c", method: "GET")
        #expect(request.url?.absoluteString == "https://bridge.example/api/v1/slices/a%2Fb%3Fc")
    }
}

// MARK: - Rules

@Suite struct SliceRulesTests {
    private var trays: [PrintTray] { PrintRules.trays(from: PrinterStatus(state: SliceFixtures.snapshot.state).ams) }

    @Test func `family groups filament types`() {
        #expect(SliceRules.family("PLA-CF") == "PLA")
        #expect(SliceRules.family("PLA Basic") == "PLA")
        #expect(SliceRules.family("TPU 95A") == "TPU")
        #expect(SliceRules.family(nil) == "")
        #expect(!SliceRules.sameFamily("", ""))
        #expect(SliceRules.sameFamily("pla", "PLA-Silk"))
    }

    @Test func `processes follow the mounted nozzle and sort by layer height`() {
        #expect(SliceRules.processes(SliceFixtures.presets, nozzle: 0.4).map(\.id) == ["p-012", "p-020"])
        #expect(SliceRules.processes(SliceFixtures.presets, nozzle: 0.8).map(\.id) == ["p-040"])
        #expect(SliceRules.processes(SliceFixtures.presets, nozzle: nil).count == 3)
        #expect(SliceRules.defaultProcess(in: SliceRules.processes(SliceFixtures.presets, nozzle: 0.4))?.id == "p-020")
    }

    @Test func `preset follows the spool filament id first`() throws {
        let a1 = try #require(trays.first { $0.label == "A1" })
        #expect(a1.trayInfoIdx == "GFA01")
        #expect(SliceRules.autoPreset(tray: a1, colourType: "PLA", presets: SliceFixtures.presets)?.id == "f-matte")
        let external = try #require(trays.first { $0.key.amsID == 255 })
        #expect(SliceRules.autoPreset(tray: external, colourType: "PLA", presets: SliceFixtures.presets)?.id == "f-pla")
        #expect(SliceRules.autoPreset(tray: nil, colourType: "PETG", presets: SliceFixtures.presets)?.id == "f-petg")
        #expect(SliceRules.autoPreset(tray: nil, colourType: "ASA", presets: SliceFixtures.presets) == nil)
    }

    @Test func `overrides are limited to the spool family and TPU stays external`() throws {
        let a1 = try #require(trays.first { $0.label == "A1" })
        #expect(SliceRules.overrides(SliceFixtures.presets, tray: a1, colourType: "PLA").map(\.id) == ["f-pla", "f-matte"])
        let left = try #require(trays.first { $0.key.amsID == 254 })
        #expect(SliceRules.overrides(SliceFixtures.presets, tray: left, colourType: "TPU").map(\.id) == ["f-tpu"])
        let ams = try #require(trays.first { $0.label == "A2" })
        #expect(SliceRules.overrides(SliceFixtures.presets, tray: ams, colourType: "TPU").map(\.id) == ["f-petg"])
    }

    @Test func `default trays prefer same material then the nearest colour and never reuse a spool`() {
        let colours = [SliceColour(type: "PLA", color: "FE0000"), SliceColour(type: "PLA", color: "FF1111")]
        let result = SliceRules.defaultTrays(colours: colours, trays: trays)
        #expect(result == [TrayKey(amsID: 0, slotID: 0), TrayKey(amsID: 255, slotID: 0)])
        #expect(SliceRules.defaultTrays(colours: [SliceColour(type: "ASA", color: nil)], trays: trays) == [nil])
        #expect(SliceRules.defaultTrays(colours: [SliceColour(type: "", color: "00FF00")], trays: trays).first == TrayKey(amsID: 0, slotID: 1))
    }

    @Test func `bed type default is textured when allowed`() {
        #expect(SliceRules.defaultBedType(from: [.cool, .textured]) == .textured)
        #expect(SliceRules.defaultBedType(from: [.cool]) == .cool)
        #expect(SliceRules.defaultBedType(from: []) == nil)
    }

    @Test func `makerworld plates repeat the profile colours`() throws {
        let json = #"{"instance_id":1,"profile_id":2,"title":"t","plates":3,"print_seconds":10,"weight_grams":1,"needs_ams":false,"filaments":[{"type":"PLA","color":"FF0000","grams":3}],"compatibility":[],"h2d_compatible":false,"nozzle_mismatch":false,"status":"other_printer","nozzle_diameter":0.4}"#
        let profile = try JSONDecoder().decode(ModelProfile.self, from: Data(json.utf8))
        let plates = SliceRules.plates(for: profile)
        #expect(plates.map(\.index) == [1, 2, 3])
        #expect(plates[0].colours == [SliceColour(type: "PLA", color: "FF0000")])
    }
}

// MARK: - Setup model

@MainActor @Suite struct SliceSetupModelTests {
    @Test func `defaults come from the printer and the trays`() async {
        let (model, _) = await setup()
        #expect(model.phase == .ready)
        #expect(model.nozzle == 0.4)
        #expect(model.processID == "p-020")
        #expect(model.bedType == .textured)
        #expect(model.rows.first?.tray == TrayKey(amsID: 0, slotID: 0))
        #expect(model.rows.first?.presetID == "f-matte")
        #expect(model.disabledReason == nil)
        #expect(model.request?.filaments.first?.tray == .init(amsID: 0, slotID: 0))
    }

    @Test func `a spool change follows the preset until the user pins one`() async {
        let (model, _) = await setup()
        model.setTray(TrayKey(amsID: 255, slotID: 0), forRow: 1)
        #expect(model.rows[0].presetID == "f-pla")
        model.setPreset("f-matte", forRow: 1)
        model.setTray(TrayKey(amsID: 0, slotID: 0), forRow: 1)
        #expect(model.rows[0].presetID == "f-matte")
        model.setPreset(nil, forRow: 1)
        #expect(model.rows[0].presetPinned == false)
        #expect(model.rows[0].presetID == "f-matte")
    }

    @Test func `slice is off with a reason while something is missing`() async {
        let (model, _) = await setup(plates: [SlicePlate(index: 1, colours: [SliceColour(type: "ASA", color: nil)])])
        #expect(model.rows[0].tray == nil)
        #expect(model.disabledReason?.contains("1") == true)
        #expect(!model.canSlice)
        #expect(model.request == nil)
        model.setTray(TrayKey(amsID: 255, slotID: 0), forRow: 1)
        #expect(model.rows[0].tray != nil)
        #expect(model.rows[0].presetID == "f-pla")
        #expect(model.disabledReason == nil)
    }

    @Test func `more than two colours is refused before sending`() async {
        let colours = (0..<3).map { _ in SliceColour(type: "PLA", color: nil) }
        let (model, api) = await setup(plates: [SlicePlate(index: 1, colours: colours)])
        #expect(model.disabledReason != nil)
        await model.slice()
        #expect(api.created.isEmpty)
    }

    @Test func `signed out device cannot slice`() async {
        let (model, api) = await setup(canControl: false)
        #expect(!model.canSlice)
        await model.slice()
        #expect(api.created.isEmpty)
    }

    @Test func `switching plate rebuilds the colour rows`() async {
        let (model, _) = await setup(plates: SliceFixtures.twoColours)
        #expect(model.rows.count == 2)
        #expect(model.rows.map(\.tray) == [TrayKey(amsID: 0, slotID: 0), TrayKey(amsID: 0, slotID: 1)])
        model.selectPlate(2)
        #expect(model.plate == 2)
        #expect(model.rows.count == 1)
        model.selectPlate(9)
        #expect(model.plate == 2)
    }

    @Test func `a stl without colours still gets one row`() async {
        let (model, _) = await setup(plates: [SlicePlate(index: 1, colours: [])])
        #expect(model.rows.count == 1)
        #expect(model.rows[0].tray != nil)
    }

    @Test func `disconnected printer blocks slicing`() async {
        let api = FakeSliceAPI()
        api.snapshot = Snapshot(connected: false, state: SliceFixtures.snapshot.state)
        let (model, _) = await setup(api: api)
        #expect(model.printerProblem != nil)
        #expect(!model.canSlice)
    }

    @Test func `slice sends one request and reuses the key for the same choices`() async {
        let api = FakeSliceAPI()
        api.createResults = [.failure(URLError(.timedOut)), .success(SliceCreated(id: "s9"))]
        let (model, _) = await setup(api: api)
        await model.slice()
        guard case .failed(let advice) = model.submission else { Issue.record("expected failure"); return }
        #expect(advice.action == .retry)
        await model.slice()
        #expect(model.submission == .started(sliceID: "s9"))
        #expect(api.created.map(\.key) == ["k1", "k1"])
        #expect(api.created[0].request == api.created[1].request)
    }

    @Test func `changed choices get a new key`() async {
        let (model, api) = await setup()
        await model.slice()
        model.resetSubmission()
        model.setProcess("p-012")
        await model.slice()
        #expect(api.created.map(\.key) == ["k1", "k2"])
        #expect(api.created[1].request.processID == "p-012")
    }

    @Test func `support is off by default and sent only when switched on`() async throws {
        let (model, api) = await setup()
        #expect(!model.support)
        let off = try #require(model.request)
        #expect(try jsonObject(off)["support"] == nil)
        model.setSupport(true)
        let on = try #require(model.request)
        #expect(try jsonObject(on)["support"] as? Bool == true)
        await model.slice()
        #expect(api.created.first?.request.support == true)
    }

    @Test func `switching support gets a new key`() async {
        let (model, api) = await setup()
        await model.slice()
        model.resetSubmission()
        model.setSupport(true)
        await model.slice()
        #expect(api.created.map(\.key) == ["k1", "k2"])
    }

    @Test func `busy slicer shows the busy text and allows retry`() async {
        let api = FakeSliceAPI()
        api.createResults = [.failure(SliceFailure(code: "slicer_busy"))]
        let (model, _) = await setup(api: api)
        await model.slice()
        #expect(model.submission == .failed(SliceText.advice(forCode: "slicer_busy")))
    }

    @Test func `loading failure is reported`() async {
        let model = SliceSetupModel(source: .input(id: "x"), title: "t", plates: SliceFixtures.oneColour,
                                    gateway: FailingSliceGateway(), plateMemory: .isolated())
        await model.load()
        guard case .failed(let text) = model.phase else { Issue.record("expected failure"); return }
        #expect(!text.isEmpty)
    }
}

struct FailingSliceGateway: SliceGateway {
    var canControl: Bool { true }
    func requestLogin() {}
    func call<T>(_ work: (any SliceAPI) async throws -> T) async throws -> T { throw URLError(.notConnectedToInternet) }
}

// MARK: - Error text

@Suite struct SliceTextTests {
    @Test func `every engine code maps to its own advice`() {
        let codes = ["slicer_busy", "slicer_unavailable", "bridge_restarted", "slice_timeout", "engine_crash", "slice_failed",
                     "preset_incompatible", "unknown_preset", "bed_filament_mismatch", "unprintable_area", "too_many_colours",
                     "unsupported_colour_layout", "disk_full", "validation_failed", "input_invalid", "source_unavailable"]
        for code in codes {
            let advice = SliceText.advice(forCode: code)
            #expect(!advice.text.isEmpty, "\(code)")
            #expect(!advice.text.contains(code), "\(code) leaked into the text")
        }
        #expect(SliceText.advice(forCode: "slicer_busy").action == .retry)
        #expect(SliceText.advice(forCode: "unprintable_area").action == .changeSetup)
        #expect(SliceText.advice(forCode: "input_invalid").action == .none)
        #expect(SliceText.advice(forCode: "brand_new_code").text.contains("brand_new_code"))
    }

    @Test func `transport errors map to plain text`() {
        #expect(SliceText.advice(for: URLError(.timedOut)).action == .retry)
        #expect(SliceText.advice(for: BridgeError.tooManyRequests).action == .retry)
        #expect(SliceText.advice(for: BridgeError.notFound) == SliceText.advice(forCode: "bridge_restarted"))
        #expect(SliceText.advice(for: SliceFailure(code: "disk_full")) == SliceText.advice(forCode: "disk_full"))
    }

    @Test func `elapsed time reads as minutes and seconds`() {
        #expect(SliceText.elapsed(75) == "1:15")
        #expect(SliceText.elapsed(-3) == "0:00")
    }

    @Test func `input names are checked`() {
        #expect(SliceInputModel.isSliceable(name: "Benchy.STL"))
        #expect(SliceInputModel.isSliceable(name: "a.3mf"))
        #expect(!SliceInputModel.isSliceable(name: ".stl"))
        #expect(!SliceInputModel.isSliceable(name: "a.gcode"))
    }
}

// MARK: - Progress model

@MainActor @Suite struct SliceProgressModelTests {
    private func make(_ api: FakeSliceAPI, spoken: Spoken = Spoken()) -> SliceProgressModel {
        SliceProgressModel(sliceID: "s1", title: "benchy", gateway: FakeSliceGateway(api: api), pollInterval: .zero,
                           sleep: { _ in }, announce: { spoken.add($0) })
    }

    @Test func `polling follows the stages to done and announces each change`() async {
        let api = FakeSliceAPI()
        let spoken = Spoken()
        api.statuses = [.success(SliceStatus(id: "s1", state: .fetching, elapsedSeconds: 1)),
                        .success(SliceStatus(id: "s1", state: .slicing, elapsedSeconds: 5, engine: "bs")),
                        .success(SliceStatus(id: "s1", state: .done, elapsedSeconds: 9, result: SliceResult(name: "x.gcode.3mf", size: 5)))]
        let model = make(api, spoken: spoken)
        await model.run()
        #expect(model.phase == .done(PrinterFile(name: "x.gcode.3mf", size: 5, modified: nil, kind: .threeMF, printable: true, storage: .usb)))
        #expect(model.elapsedSeconds == 9)
        #expect(model.engine == "bs")
        #expect(spoken.items == [SliceText.title(.fetching), SliceText.title(.slicing), SliceText.title(.done)])
        #expect(model.status(of: .fetching) == .complete)
    }

    @Test func `step status marks done, current and waiting`() {
        let model = make(FakeSliceAPI())
        model.apply(SliceStatus(id: "s1", state: .slicing))
        #expect(model.status(of: .preparing) == .complete)
        #expect(model.status(of: .slicing) == .current)
        #expect(model.status(of: .uploading) == .pending)
    }

    @Test func `a failed job shows the advice for its code`() async {
        let api = FakeSliceAPI()
        api.statuses = [.success(SliceStatus(id: "s1", state: .failed, error: .init(code: "unprintable_area", message: nil)))]
        let model = make(api)
        await model.run()
        #expect(model.phase == .failed(SliceText.advice(forCode: "unprintable_area")))
    }

    @Test func `done without a result is not trusted`() async {
        let api = FakeSliceAPI()
        api.statuses = [.success(SliceStatus(id: "s1", state: .done))]
        let model = make(api)
        await model.run()
        #expect(model.phase == .failed(SliceText.advice(forCode: "validation_failed")))
    }

    @Test func `a few poll failures are tolerated, a run of them is not`() async {
        let api = FakeSliceAPI()
        api.statuses = [.failure(URLError(.timedOut)), .failure(URLError(.timedOut)),
                        .success(SliceStatus(id: "s1", state: .canceled))]
        let tolerant = make(api)
        await tolerant.run()
        #expect(tolerant.phase == .canceled)

        let down = FakeSliceAPI()
        down.statuses = [.failure(URLError(.timedOut))]
        let model = make(down)
        await model.run()
        #expect(down.statusCalls == SliceProgressModel.maxConsecutiveFailures)
        guard case .failed(let advice) = model.phase else { Issue.record("expected failure"); return }
        #expect(advice.action == .retry)
    }

    @Test func `a vanished job ends at once`() async {
        let api = FakeSliceAPI()
        api.statuses = [.failure(BridgeError.notFound)]
        let model = make(api)
        await model.run()
        #expect(model.phase == .failed(SliceText.advice(forCode: "bridge_restarted")))
        #expect(api.statusCalls == 1)
    }

    @Test func `cancel asks the bridge and ends as cancelled`() async {
        let api = FakeSliceAPI()
        let model = make(api)
        await model.cancel()
        #expect(api.cancelled == ["s1"])
        #expect(model.phase == .canceled)
        #expect(model.isFinished)
    }

    @Test func `a failed cancel leaves the job running`() async {
        let api = FakeSliceAPI()
        api.cancelResult = .failure(URLError(.timedOut))
        let model = make(api)
        await model.cancel()
        #expect(!model.isFinished)
        #expect(!model.isCancelling)
    }

    @Test func `a finished job is not changed by a late status`() {
        let model = make(FakeSliceAPI())
        model.apply(SliceStatus(id: "s1", state: .canceled))
        model.apply(SliceStatus(id: "s1", state: .slicing))
        #expect(model.phase == .canceled)
    }
}

// MARK: - Sides, used filaments, remembered plate

private func sideTray(_ ams: Int, _ slot: Int, _ label: String, material: String? = "PLA", colour: String = "FF0000", side: Int?) -> PrintTray {
    PrintTray(key: TrayKey(amsID: ams, slotID: slot), label: label, material: material, subBrand: nil, colorHex: colour,
              attachedExtruder: side, extruderReported: side != nil)
}

@Suite struct SliceSideTests {
    /// AMS A feeds the left nozzle, AMS B the right one.
    private var trays: [PrintTray] {
        [sideTray(0, 0, "A1", colour: "FF0000", side: 1), sideTray(0, 1, "A2", colour: "EE0000", side: 1),
         sideTray(1, 0, "B1", colour: "0000FF", side: 0)]
    }

    @Test func `plate decodes the used filaments and falls back to all`() throws {
        let json = #"{"index":1,"filaments":[{"type":"PLA"},{"type":"PETG"},{"type":"ABS"}],"used":[3,1]}"#
        let plate = try JSONDecoder().decode(SlicePlate.self, from: Data(json.utf8))
        #expect(plate.requiredIndexes == [1, 3])
        let old = try JSONDecoder().decode(SlicePlate.self, from: Data(#"{"index":1,"filaments":[{"type":"PLA"},{"type":"PETG"}]}"#.utf8))
        #expect(old.used == nil)
        #expect(old.requiredIndexes == [1, 2])
        let bogus = SlicePlate(index: 1, colours: [SliceColour(type: "PLA", color: nil)], used: [7])
        #expect(bogus.requiredIndexes == [1])
    }

    @Test func `result decodes the nozzle per filament`() throws {
        let result = try JSONDecoder().decode(SliceResult.self, from: Data(#"{"name":"a.gcode.3mf","size":1,"extruders":[0,1]}"#.utf8))
        #expect(result.extruders == [0, 1])
        #expect(try JSONDecoder().decode(SliceResult.self, from: Data(#"{"name":"a"}"#.utf8)).extruders.isEmpty)
    }

    @Test func `two colours spread over both nozzles when the material allows`() {
        let colours = [SliceColour(type: "PLA", color: "FF0000"), SliceColour(type: "PLA", color: "EE0000")]
        #expect(SliceRules.defaultTrays(colours: colours, trays: trays) == [TrayKey(amsID: 0, slotID: 0), TrayKey(amsID: 1, slotID: 0)])
        // material still wins: PETG exists on one side only
        let mixed = trays + [sideTray(1, 1, "B2", material: "PETG", colour: "00FF00", side: 0)]
        let petg = [SliceColour(type: "PLA", color: "FF0000"), SliceColour(type: "PETG", color: "00FF00")]
        #expect(SliceRules.defaultTrays(colours: petg, trays: mixed) == [TrayKey(amsID: 0, slotID: 0), TrayKey(amsID: 1, slotID: 1)])
        // spools on one side only: unchanged behaviour
        let oneSide = Array(trays.prefix(2))
        #expect(SliceRules.defaultTrays(colours: colours, trays: oneSide) == [TrayKey(amsID: 0, slotID: 0), TrayKey(amsID: 0, slotID: 1)])
    }

    @Test func `needs say which side and flag a spool on the other one`() {
        let needs = SliceRules.sideNeeds(extruders: [0, 1, -1],
                                         choices: [(1, TrayKey(amsID: 0, slotID: 0)), (2, TrayKey(amsID: 0, slotID: 1)), (3, nil)],
                                         trays: trays)
        #expect(needs[0].extruder == 0)
        #expect(needs[0].problem == .chosenOnOtherSide(label: "A1"))
        #expect(needs[0].sources.contains("external right"))
        #expect(needs[1].extruder == 1)
        #expect(needs[1].problem == nil)
        #expect(needs[2].extruder == -1 && needs[2].sources.isEmpty && needs[2].problem == nil)
        #expect(SliceText.needLine(needs[0]).contains("1"))
        #expect(SliceText.needProblem(needs[0]) != nil)
        #expect(SliceText.needProblem(needs[1]) == nil)
    }

    @Test func `no loaded spool on the needed side is reported`() {
        let left = Array(trays.prefix(2))
        let needs = SliceRules.sideNeeds(extruders: [0], choices: [(1, nil)], trays: left)
        #expect(needs[0].problem == .noLoadedSpool)
    }
}

@MainActor @Suite struct SliceUsedFilamentTests {
    @Test func `only used colours become rows and the rest follow the first`() async {
        let colours = [SliceColour(type: "PLA", color: "FF0000"), SliceColour(type: "PETG", color: "00FF00"), SliceColour(type: "ABS", color: nil)]
        let (model, _) = await setup(plates: [SlicePlate(index: 1, colours: colours, used: [2])])
        #expect(model.rows.map(\.index) == [2])
        let request = model.request
        #expect(request?.filaments.map(\.index) == [1, 2, 3])
        #expect(request?.filaments[0].presetID == request?.filaments[1].presetID)
        #expect(request?.filaments[2].tray == request?.filaments[1].tray)
        #expect(model.disabledReason == nil)
    }

    @Test func `the colour limit counts used filaments only`() async {
        let colours = (0..<4).map { _ in SliceColour(type: "PLA", color: nil) }
        let (model, _) = await setup(plates: [SlicePlate(index: 1, colours: colours, used: [1, 4])])
        #expect(model.rows.count == 2)
        #expect(model.request?.filaments.count == 4)
    }

    @Test func `the build plate is remembered only after the job is done`() async {
        let memory = PlateMemory.isolated()
        let api = FakeSliceAPI()
        let model = SliceSetupModel(source: .input(id: "in1"), title: "benchy", plates: SliceFixtures.oneColour,
                                    gateway: FakeSliceGateway(api: api), makeKey: { "k" }, plateMemory: memory)
        await model.load()
        model.setBedType(.cool)
        await model.slice()
        #expect(memory.preferred(marker: nil) == nil)
        model.rememberPlate()
        #expect(memory.preferred(marker: nil) == .cool)
    }

    @Test func `progress reports needs and calls back only on success`() async {
        var done = 0
        let api = FakeSliceAPI()
        api.statuses = [.success(SliceStatus(id: "s1", state: .done, result: SliceResult(name: "x.gcode.3mf", extruders: [1])))]
        let trays = [sideTray(0, 0, "A1", side: 1)]
        let model = SliceProgressModel(sliceID: "s1", title: "t", gateway: FakeSliceGateway(api: api), pollInterval: .zero,
                                       sleep: { _ in }, announce: { _ in },
                                       choices: [(1, TrayKey(amsID: 0, slotID: 0))], trays: trays, onDone: { done += 1 })
        await model.run()
        #expect(done == 1)
        #expect(model.needs.map(\.extruder) == [1])
        #expect(model.needs.first?.problem == nil)

        let failing = FakeSliceAPI()
        failing.statuses = [.success(SliceStatus(id: "s1", state: .failed, error: .init(code: "slice_failed", message: nil)))]
        let other = SliceProgressModel(sliceID: "s1", title: "t", gateway: FakeSliceGateway(api: failing), pollInterval: .zero,
                                       sleep: { _ in }, announce: { _ in }, onDone: { done += 1 })
        await other.run()
        #expect(done == 1)
    }
}
