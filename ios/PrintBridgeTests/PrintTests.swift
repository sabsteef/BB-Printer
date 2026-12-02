import Foundation
import Testing
@testable import PrintBridge

// MARK: - Fakes

nonisolated final class FakePrintAPI: PrintAPI, @unchecked Sendable {
    private let lock = NSLock()
    var available = true
    var snapshot = Snapshot(connected: true, state: PrintFixtures.state)
    /// Each call pops one preview; the last one repeats.
    var previews: [PrintPreview] = [PrintFixtures.preview(token: "t1")]
    var startResults: [Result<PrintResult, any Error>] = [.success(PrintResult(subtaskName: "benchy", plate: 1))]
    var startDelay: Duration?
    var snapshotError: (any Error)?
    var previewError: (any Error)?
    private(set) var started: [(request: PrintStartRequest, key: String)] = []
    private(set) var previewCalls = 0

    func preview(storage: FileStorage, dir: FileDirectory, name: String, plate: Int) async throws -> PrintPreview {
        if let previewError { throw previewError }
        return lock.withLock {
            previewCalls += 1
            let first = previews[0]
            if previews.count > 1 { previews.removeFirst() }
            return first
        }
    }

    func printerSnapshot() async throws -> Snapshot {
        if let snapshotError { throw snapshotError }
        return snapshot
    }
    func startAvailable() async throws -> Bool { available }

    func startPrint(_ request: PrintStartRequest, idempotencyKey: String) async throws -> PrintResult {
        lock.withLock { started.append((request, idempotencyKey)) }
        if let startDelay { try await Task.sleep(for: startDelay) }
        return try lock.withLock { () -> Result<PrintResult, any Error> in
            let first = startResults[0]
            if startResults.count > 1 { startResults.removeFirst() }
            return first
        }.get()
    }
}

@MainActor final class FakePrintGateway: PrintGateway {
    let api: FakePrintAPI
    var canControl = true
    init(api: FakePrintAPI) { self.api = api }
    func requestLogin() {}
    func call<T>(_ work: (any PrintAPI) async throws -> T) async throws -> T { try await work(api) }
}

nonisolated enum PrintFixtures {
    static let state: JSONValue = {
        let json = """
        {"print":{"gcode_state":"IDLE","print_error":0,"hms":[],
          "ams":{"ams":[{"id":"0","info":"3","tray":[
            {"id":"0","tray_type":"PLA","tray_color":"FF0000FF"},
            {"id":"1","tray_type":"PETG","tray_color":"00FF00FF"},
            {"id":"2","state":10}]}]},
          "vir_slot":[{"id":"255","tray_type":"PLA","tray_color":"000000FF"},{"id":"254","tray_type":"TPU","tray_color":"FFFFFFFF"}]}}
        """
        return try! JSONDecoder().decode(JSONValue.self, from: Data(json.utf8))
    }()

    static let filament = FilamentMeta(id: 1, type: "PLA", color: "#FF0000FF", usedGrams: 5, usedMeters: 2, extruder: 0)
    static let meta = FileMeta(name: "benchy.3mf", plates: [PlateMeta(index: 1, filaments: [filament]), PlateMeta(index: 2, filaments: [filament])])
    static let file = PrinterFile(name: "benchy.3mf", size: 10, modified: nil, kind: .threeMF, printable: nil, storage: .usb)

    static func preview(token: String, ams: Int = 0, slot: Int = 0, expires: Int = 120) -> PrintPreview {
        PrintPreview(plate: 1, mapping: [PrintMapEntry(filamentID: 1, amsID: ams, slotID: slot)], confirmToken: token, expiresInSeconds: expires)
    }
}

@MainActor private final class Clock {
    var date = Date(timeIntervalSince1970: 1000)
}

@MainActor private func makeModel(_ api: FakePrintAPI = FakePrintAPI(), clock: Clock = Clock(),
                                  keys: [String] = ["key-0000000000000001", "key-0000000000000002", "key-0000000000000003"],
                                  meta: FileMeta = PrintFixtures.meta) -> PrintSheetModel {
    var remaining = keys
    return PrintSheetModel(file: PrintFixtures.file, directory: .root, meta: meta, initialPlate: 1,
                           gateway: FakePrintGateway(api: api), now: { clock.date },
                           makeKey: { remaining.isEmpty ? "key-fallback0000000" : remaining.removeFirst() })
}

private func jsonObject(_ value: some Encodable) throws -> [String: Any] {
    try #require(try JSONSerialization.jsonObject(with: JSONEncoder().encode(value)) as? [String: Any])
}

// MARK: - Encoding

@Suite struct PrintEncodingTests {
    @Test func `request uses the exact field names of the bridge`() throws {
        let request = PrintStartRequest(storage: "usb", dir: "root", name: "benchy.3mf", plate: 2,
                                        mapping: [PrintMapEntry(filamentID: 1, amsID: 255, slotID: 0)],
                                        options: PrintOptions(), bedClearConfirmed: true, confirmToken: "tok", nozzleUnverifiedAck: false)
        let object = try jsonObject(request)
        #expect(Set(object.keys) == ["storage", "dir", "name", "plate", "mapping", "options", "bed_clear_confirmed", "confirm_token", "nozzle_unverified_ack", "bed_type_mismatch_ack"])
        #expect(object["bed_clear_confirmed"] as? Bool == true)
        #expect(object["confirm_token"] as? String == "tok")
        let entry = try #require((object["mapping"] as? [[String: Any]])?.first)
        #expect(Set(entry.keys) == ["filament_id", "ams_id", "slot_id"])
        let options = try #require(object["options"] as? [String: Any])
        #expect(Set(options.keys) == ["bed_leveling", "flow_calibration", "vibration_calibration", "first_layer_inspection",
                                      "timelapse", "nozzle_offset_calibration", "allow_material_mismatch"])
        #expect(options["bed_leveling"] as? String == "auto")
        #expect(options["allow_material_mismatch"] as? Bool == false)
    }

    @Test func `preview decodes nulls and the token`() throws {
        let preview = try JSONDecoder().decode(PrintPreview.self, from: Data(#"{"plate":1,"mapping":null,"warnings":null,"confirm_token":"abc","expires_in_s":120}"#.utf8))
        #expect(preview.mapping.isEmpty && preview.warnings.isEmpty)
        #expect(preview.confirmToken == "abc" && preview.expiresInSeconds == 120)
    }

    @Test func `result decodes warnings`() throws {
        let result = try JSONDecoder().decode(PrintResult.self, from: Data(#"{"status":"sent","subtask_name":"b","plate":1,"warnings":[{"code":"color_mismatch","filament_id":1}]}"#.utf8))
        #expect(result.warnings == [PrintWarning(code: "color_mismatch", filamentID: 1)])
    }
}

// MARK: - Client

@Suite struct PrintClientTests {
    private func setup() -> (StubServer, BridgeClient) {
        let server = StubServer()
        var config = server.config
        config.deviceToken = "dev-token"
        return (server, server.client(config))
    }

    @Test func `start sends key header, device token and exact body`() async throws {
        let (server, client) = setup()
        server.reply("/api/v1/prints", json: #"{"status":"sent","subtask_name":"benchy","plate":1,"warnings":[]}"#, status: 202)
        let request = PrintStartRequest(storage: "usb", dir: "root", name: "benchy.3mf", plate: 1, mapping: [], options: PrintOptions(),
                                        bedClearConfirmed: true, confirmToken: "tok", nozzleUnverifiedAck: false)
        let result = try await client.startPrint(request, idempotencyKey: "key-0000000000000001")
        #expect(result.subtaskName == "benchy")
        let sent = try #require(server.requests(to: "/api/v1/prints").first)
        #expect(sent.httpMethod == "POST")
        #expect(sent.value(forHTTPHeaderField: "Idempotency-Key") == "key-0000000000000001")
        #expect(sent.value(forHTTPHeaderField: "X-Device-Token") == "dev-token")
    }

    @Test func `422 keeps its reason and 404 without a body means start is off`() async throws {
        let (server, client) = setup()
        server.reply("/api/v1/prints", json: #"{"error":"x","code":"mapping_incomplete","reason":"missing_filament"}"#, status: 422)
        let request = PrintStartRequest(storage: "usb", dir: "root", name: "a.3mf", plate: 1, mapping: [], options: PrintOptions(),
                                        bedClearConfirmed: true, confirmToken: "t", nozzleUnverifiedAck: false)
        do {
            _ = try await client.startPrint(request, idempotencyKey: "key-0000000000000001")
            Issue.record("expected a refusal")
        } catch let failure as PrintFailure {
            #expect(failure.status == 422 && failure.key == "missing_filament" && !failure.isStartDisabled)
        }
        server.reply("/api/v1/info", json: #"{"login_methods":[],"device_trusted":true}"#)
        server.reply("/api/v1/prints", StubServer.Reply(status: 404, body: "404 page not found\n"))
        #expect(try await client.startAvailable() == false)
        server.reply("/api/v1/prints", json: #"{"error":"Idempotency-Key must be 16-64 letters","code":"invalid_request"}"#, status: 400)
        #expect(try await client.startAvailable() == true)
    }

    @Test func `info decides availability, the probe is only the fallback`() async throws {
        let (server, client) = setup()
        server.reply("/api/v1/info", json: #"{"login_methods":["password"],"device_trusted":true,"print_start":false}"#)
        #expect(try await client.startAvailable() == false)
        #expect(server.requests(to: "/api/v1/prints").isEmpty)
        server.reply("/api/v1/info", json: #"{"login_methods":["password"],"device_trusted":true,"print_start":true}"#)
        #expect(try await client.startAvailable() == true)
        #expect(server.requests(to: "/api/v1/prints").isEmpty)
        server.reply("/api/v1/info", json: #"{"login_methods":["password"],"device_trusted":true}"#)
        server.reply("/api/v1/prints", StubServer.Reply(status: 404, body: "404 page not found\n"))
        #expect(try await client.startAvailable() == false)
        #expect(server.requests(to: "/api/v1/prints").count == 1)
    }

    @Test func `login problems stay bridge errors`() async throws {
        let (server, client) = setup()
        server.reply("/api/v1/prints/preview", json: #"{"error":"log in","code":"login_required"}"#, status: 401)
        await #expect(throws: BridgeError.loginRequired) {
            try await client.preview(storage: .usb, dir: .root, name: "a.3mf", plate: 1)
        }
    }

    @Test func `preview sends the query`() async throws {
        let (server, client) = setup()
        server.reply("/api/v1/prints/preview", json: #"{"plate":2,"mapping":[],"warnings":[],"confirm_token":"x","expires_in_s":120}"#)
        _ = try await client.preview(storage: .usb, dir: .root, name: "a b.3mf", plate: 2)
        let query = try #require(server.requests(to: "/api/v1/prints/preview").first?.url?.query)
        #expect(query.contains("storage=usb") && query.contains("plate=2") && query.contains("name=a%20b.3mf"))
    }
}

// MARK: - Texts and rules

@Suite struct PrintTextTests {
    @Test func `every bridge reason has Dutch text`() {
        let reasons = ["bed_not_confirmed", "not_connected", "state_stale", "printer_busy", "printer_state_unknown", "print_error_active",
                       "start_pending", "not_sliced", "wrong_printer_model", "nozzle_mismatch", "nozzle_unverified", "tray_empty",
                       "tray_wrong_extruder", "tray_extruder_unknown", "bed_type_mismatch", "tpu_not_allowed", "material_mismatch", "material_band_mismatch",
                       "ams_ht_unsupported", "hms_error_active", "confirm_token_invalid", "print_start_disabled", "mapping_required",
                       "mapping_incomplete", "unknown_filament", "duplicate_filament", "missing_filament", "duplicate_tray",
                       "extruder_unknown", "too_many_filaments", "idempotency_key_conflict", "too_many_keys", "printer_offline", "not_configured", "printer_unavailable"]
        for reason in reasons {
            let failure = PrintFailure(status: 412, code: "precondition_failed", reason: reason, message: "english", retryAfter: nil)
            let text = PrintText.failureMessage(failure)
            #expect(text != "english" && !text.hasPrefix("Bridge error"), "\(reason)")
        }
    }

    @Test func `status fallbacks and disabled notice`() {
        #expect(PrintText.failureMessage(PrintFailure(status: 404, code: nil, reason: nil, message: "", retryAfter: nil)) == "Starting prints is switched off on the bridge.")
        #expect(PrintText.failureMessage(PrintFailure(status: 404, code: "not_found", reason: nil, message: "", retryAfter: nil)).contains("no longer on the printer"))
        #expect(PrintText.failureMessage(PrintFailure(status: 429, code: "rate_limited", reason: nil, message: "", retryAfter: 10)).contains("10 seconds"))
        #expect(PrintText.failureMessage(PrintFailure(status: 503, code: "busy", reason: nil, message: "", retryAfter: 2)).contains("reading the file"))
        #expect(PrintText.failureMessage(PrintFailure(status: 502, code: "printer_unavailable", reason: nil, message: "english", retryAfter: nil)).contains("did not accept the job"))
        #expect(PrintText.failureMessage(PrintFailure(status: 409, code: "not_configured", reason: nil, message: "english", retryAfter: nil)).contains("set up"))
        #expect(!PrintText.failureMessage(PrintFailure(status: 418, code: "x", reason: nil, message: "english", retryAfter: nil)).contains("english"))
        #expect(PrintText.message(for: BridgeError.server(status: 500, message: "english")) == "Bridge error 500.")
        #expect(PrintText.message(for: URLError(.notConnectedToInternet)) == PrintText.offline)
        #expect(PrintText.message(for: CancellationError()) == nil)
    }
}

@Suite struct PrintRulesTests {
    @Test func `trays cover AMS slots and external spools`() {
        let ams = AMSStatus(print: PrintFixtures.state["print"])
        let trays = PrintRules.trays(from: ams)
        #expect(trays.map(\.label) == ["A1", "A2", "A3", "External left", "External right"] || trays.map(\.label) == ["A1", "A2", "A3", "External right", "External left"])
        #expect(trays.first { $0.label == "A3" }?.isEmpty == true)
    }

    @Test func `blocks mirror the bridge refusals`() {
        let pla = FilamentMeta(id: 1, type: "PLA", color: "", usedGrams: 0, usedMeters: 0, extruder: 0)
        let tpu = FilamentMeta(id: 2, type: "TPU", color: "", usedGrams: 0, usedMeters: 0, extruder: 0)
        func tray(_ ams: Int, _ material: String?) -> PrintTray { PrintTray(key: TrayKey(amsID: ams, slotID: 0), label: "x", material: material, subBrand: nil, colorHex: nil) }
        #expect(PrintRules.block(tray(0, nil), for: pla, taken: []) == .empty)
        #expect(PrintRules.block(tray(128, "PLA"), for: pla, taken: []) == .ht)
        #expect(PrintRules.block(tray(0, "TPU"), for: tpu, taken: []) == .tpuOnlyRightExternal)
        #expect(PrintRules.block(tray(255, "TPU"), for: tpu, taken: []) == nil)
        #expect(PrintRules.block(tray(254, "PLA"), for: pla, taken: []) == .otherExtruder)
        #expect(PrintRules.block(tray(0, "PLA"), for: pla, taken: [TrayKey(amsID: 0, slotID: 0)]) == .taken)
        #expect(PrintRules.block(tray(0, "PLA"), for: pla, taken: []) == nil)
    }

    @Test func `material mismatch is advisory by family`() {
        #expect(!PrintRules.materialMismatch(filament: "PLA", tray: "PLA"))
        #expect(!PrintRules.materialMismatch(filament: "PLA", tray: "PLA-CF"))
        #expect(PrintRules.materialMismatch(filament: "PLA", tray: "PETG"))
        #expect(!PrintRules.materialMismatch(filament: "PLA", tray: nil))
    }
}

// MARK: - Model

@Suite @MainActor struct PrintSheetModelTests {
    private func ready(_ api: FakePrintAPI = FakePrintAPI(), clock: Clock = Clock()) async -> PrintSheetModel {
        let model = makeModel(api, clock: clock)
        await model.load()
        return model
    }

    @Test func `load prefills the mapping from the preview`() async {
        let model = await ready()
        #expect(model.phase == .ready)
        #expect(model.rows.map(\.tray) == [TrayKey(amsID: 0, slotID: 0)])
        #expect(model.allMapped)
    }

    @Test func `no submit without bed confirmation`() async {
        let api = FakePrintAPI()
        let model = await ready(api)
        #expect(!model.canStart)
        await model.start()
        #expect(api.started.isEmpty)
        model.bedClearConfirmed = true
        #expect(model.canStart)
        await model.start()
        #expect(api.started.count == 1)
        #expect(api.started.first?.request.bedClearConfirmed == true)
        #expect(api.started.first?.request.confirmToken == "t1")
        #expect(model.phase == .sent(PrintResult(subtaskName: "benchy", plate: 1)))
    }

    @Test func `no submit while a filament is unmapped`() async {
        let api = FakePrintAPI()
        api.previews = [PrintPreview(plate: 1, mapping: [], warnings: [PrintWarning(code: "no_match", filamentID: 1)], confirmToken: "t")]
        let model = await ready(api)
        model.bedClearConfirmed = true
        #expect(!model.allMapped && !model.canStart)
        model.setTray(TrayKey(amsID: 255, slotID: 0), forFilament: 1)
        #expect(model.canStart)
    }

    @Test func `a second tap while sending does not submit twice`() async {
        let api = FakePrintAPI()
        api.startDelay = .milliseconds(50)
        let model = await ready(api)
        model.bedClearConfirmed = true
        async let first: Void = model.start()
        async let second: Void = model.start()
        _ = await (first, second)
        #expect(api.started.count == 1)
    }

    @Test func `retry after no answer reuses the idempotency key`() async {
        let api = FakePrintAPI()
        api.startResults = [.failure(URLError(.timedOut)), .success(PrintResult(subtaskName: "benchy", plate: 1))]
        let model = await ready(api)
        model.bedClearConfirmed = true
        await model.start()
        #expect(model.notice == PrintText.outcomeUnknown && model.phase == .ready)
        await model.start()
        #expect(api.started.map(\.key) == ["key-0000000000000001", "key-0000000000000001"])
        #expect(api.started[0].request == api.started[1].request)
        #expect(model.phase == .sent(PrintResult(subtaskName: "benchy", plate: 1)))
    }

    @Test func `a refusal ends the attempt, the next one gets a new key`() async {
        let api = FakePrintAPI()
        api.startResults = [.failure(PrintFailure(status: 412, code: "precondition_failed", reason: "printer_busy", message: "", retryAfter: nil)),
                            .success(PrintResult(subtaskName: "benchy", plate: 1))]
        let model = await ready(api)
        model.bedClearConfirmed = true
        await model.start()
        #expect(model.notice == "The printer is busy.")
        await model.start()
        #expect(api.started.map(\.key) == ["key-0000000000000001", "key-0000000000000002"])
    }

    @Test func `an expired preview is refetched and the bed is asked again`() async {
        let api = FakePrintAPI()
        api.previews = [PrintFixtures.preview(token: "old", expires: 120), PrintFixtures.preview(token: "new")]
        let clock = Clock()
        let model = await ready(api, clock: clock)
        model.bedClearConfirmed = true
        clock.date.addTimeInterval(115)
        await model.start()
        #expect(api.started.isEmpty)
        #expect(api.previewCalls == 2)
        #expect(!model.bedClearConfirmed && !model.canStart)
        #expect(model.notice == PrintText.tokenExpired)
        model.bedClearConfirmed = true
        await model.start()
        #expect(api.started.first?.request.confirmToken == "new")
    }

    @Test func `a token the bridge rejects takes the same path`() async {
        let api = FakePrintAPI()
        api.previews = [PrintFixtures.preview(token: "old"), PrintFixtures.preview(token: "new")]
        api.startResults = [.failure(PrintFailure(status: 412, code: "precondition_failed", reason: "confirm_token_invalid", message: "", retryAfter: nil))]
        let model = await ready(api)
        model.bedClearConfirmed = true
        await model.start()
        #expect(api.started.count == 1)
        #expect(!model.bedClearConfirmed)
        #expect(model.notice == PrintText.tokenExpired)
        #expect(api.previewCalls == 2)
    }

    @Test func `print start off on the bridge shows the notice and no start`() async {
        let api = FakePrintAPI()
        api.available = false
        let model = await ready(api)
        model.bedClearConfirmed = true
        #expect(model.phase == .disabled && !model.canStart)
        await model.start()
        #expect(api.started.isEmpty && api.previewCalls == 0)
    }

    @Test func `a 404 on the start itself is mapped to the disabled text`() async {
        let api = FakePrintAPI()
        api.startResults = [.failure(PrintFailure(status: 404, code: nil, reason: nil, message: "", retryAfter: nil))]
        let model = await ready(api)
        model.bedClearConfirmed = true
        await model.start()
        #expect(model.notice == "Starting prints is switched off on the bridge.")
    }

    @Test func `material mismatch needs the extra confirmation`() async {
        let api = FakePrintAPI()
        api.previews = [PrintFixtures.preview(token: "t", ams: 0, slot: 1)] // PETG tray for a PLA filament
        let model = await ready(api)
        model.bedClearConfirmed = true
        #expect(model.hasMismatch && !model.canStart)
        model.setAllowMaterialMismatch(true)
        #expect(model.canStart)
        await model.start()
        #expect(api.started.first?.request.options.allowMaterialMismatch == true)
    }

    @Test func `the override flag is only sent when it applies`() async {
        let api = FakePrintAPI()
        let model = await ready(api)
        model.bedClearConfirmed = true
        model.setAllowMaterialMismatch(true)
        await model.start()
        #expect(api.started.first?.request.options.allowMaterialMismatch == false)
    }

    @Test func `a nozzle_unverified refusal offers the acknowledgement`() async {
        let api = FakePrintAPI()
        api.startResults = [.failure(PrintFailure(status: 412, code: "precondition_failed", reason: "nozzle_unverified", message: "", retryAfter: nil)),
                            .success(PrintResult(subtaskName: "b", plate: 1))]
        let model = await ready(api)
        model.bedClearConfirmed = true
        await model.start()
        #expect(model.showsNozzleAck && !model.canStart)
        model.nozzleUnverifiedAck = true
        await model.start()
        #expect(api.started.last?.request.nozzleUnverifiedAck == true)
        #expect(api.started.first?.request.nozzleUnverifiedAck == false)
    }

    @Test func `a 409 key conflict keeps the attempt and its key`() async {
        let api = FakePrintAPI()
        api.startResults = [.failure(PrintFailure(status: 409, code: "conflict", reason: "idempotency_key_conflict", message: "english", retryAfter: nil)),
                            .success(PrintResult(subtaskName: "b", plate: 1))]
        let model = await ready(api)
        model.bedClearConfirmed = true
        await model.start()
        #expect(model.notice == "Wait a moment, the previous request is still running.")
        await model.start()
        #expect(api.started.map(\.key) == ["key-0000000000000001", "key-0000000000000001"])
    }

    @Test func `load errors say which step failed`() async {
        let snapshotFails = FakePrintAPI()
        snapshotFails.snapshotError = URLError(.notConnectedToInternet)
        let a = await ready(snapshotFails)
        #expect(a.phase == .failed("Loading the printer status failed. \(PrintText.offline)"))
        let previewFails = FakePrintAPI()
        previewFails.previewError = PrintFailure(status: 404, code: "not_found", reason: nil, message: "english", retryAfter: nil)
        let b = await ready(previewFails)
        guard case .failed(let text) = b.phase else { Issue.record("expected failure"); return }
        #expect(text.hasPrefix("Loading the preview failed.") && !text.contains("english"))
    }

    @Test func `a busy printer blocks start`() async {
        let api = FakePrintAPI()
        api.snapshot = Snapshot(connected: true, state: try! JSONDecoder().decode(JSONValue.self, from: Data(#"{"print":{"gcode_state":"RUNNING"}}"#.utf8)))
        let model = await ready(api)
        model.bedClearConfirmed = true
        #expect(model.printerProblem != nil && !model.canStart)
    }

    @Test func `login required asks for login`() async {
        let api = FakePrintAPI()
        api.startResults = [.failure(BridgeError.loginRequired)]
        let model = await ready(api)
        model.bedClearConfirmed = true
        await model.start()
        #expect(model.needsLogin)
    }

    @Test func `choosing another plate fetches a new preview and clears the confirmation`() async {
        let api = FakePrintAPI()
        let model = await ready(api)
        model.bedClearConfirmed = true
        await model.selectPlate(2)
        #expect(model.selectedPlate == 2 && !model.bedClearConfirmed && api.previewCalls == 2)
    }
}

// MARK: - Build plate and filament rows

@Suite @MainActor struct PrintBedTypeTests {
    private func ready(sliced: PrintBedType?, api: FakePrintAPI = FakePrintAPI()) async -> PrintSheetModel {
        api.previews = [PrintPreview(plate: 1, mapping: [PrintMapEntry(filamentID: 1, amsID: 0, slotID: 0)],
                                     confirmToken: "t", bedType: sliced)]
        let model = makeModel(api)
        await model.load()
        model.bedClearConfirmed = true
        return model
    }

    @Test func `request encodes the plate keys only when set`() throws {
        var request = PrintStartRequest(storage: "usb", dir: "root", name: "b.3mf", plate: 1, mapping: [], options: PrintOptions(),
                                        bedClearConfirmed: true, confirmToken: "t", nozzleUnverifiedAck: false)
        #expect(try jsonObject(request)["bed_type"] == nil)
        request.bedType = .textured
        request.bedTypeMismatchAck = true
        let object = try jsonObject(request)
        #expect(object["bed_type"] as? String == "textured_plate")
        #expect(object["bed_type_mismatch_ack"] as? Bool == true)
    }

    @Test func `preview decodes the sliced plate, unknown names fall away`() throws {
        let json = #"{"plate":1,"mapping":[],"warnings":[],"confirm_token":"a","bed_type":"eng_plate","bed_types":["cool_plate","new_plate","eng_plate"]}"#
        let preview = try JSONDecoder().decode(PrintPreview.self, from: Data(json.utf8))
        #expect(preview.bedType == .engineering && preview.bedTypes == [.cool, .engineering])
        let bare = try JSONDecoder().decode(PrintPreview.self, from: Data(#"{"plate":1,"confirm_token":"a","bed_type":"3d_effect_plate"}"#.utf8))
        #expect(bare.bedType == nil && bare.bedTypes == PrintBedType.allCases)
    }

    @Test func `the sliced plate is the default and is sent`() async {
        let api = FakePrintAPI()
        let model = await ready(sliced: .cool, api: api)
        #expect(model.effectiveBedType == .cool && !model.bedTypeDiffers && model.canStart)
        await model.start()
        #expect(api.started.first?.request.bedType == .cool)
        #expect(api.started.first?.request.bedTypeMismatchAck == false)
    }

    @Test func `another plate needs its own confirmation`() async {
        let api = FakePrintAPI()
        let model = await ready(sliced: .cool, api: api)
        model.setBedType(.textured)
        #expect(model.bedTypeDiffers && !model.canStart)
        model.bedTypeMismatchAck = true
        #expect(model.canStart)
        await model.start()
        #expect(api.started.first?.request.bedType == .textured)
        #expect(api.started.first?.request.bedTypeMismatchAck == true)
    }

    @Test func `changing the plate again voids the confirmation`() async {
        let model = await ready(sliced: .cool)
        model.setBedType(.textured)
        model.bedTypeMismatchAck = true
        model.setBedType(.engineering)
        #expect(!model.bedTypeMismatchAck && !model.canStart)
        model.setBedType(.cool)
        #expect(model.canStart)
    }

    @Test func `an unknown sliced plate sends nothing until chosen and needs no confirmation`() async {
        let api = FakePrintAPI()
        let model = await ready(sliced: nil, api: api)
        #expect(model.canStart && !model.bedTypeDiffers)
        model.setBedType(.highTemp)
        #expect(model.canStart && !model.bedTypeDiffers)
        model.setBedType(nil)
        await model.start()
        #expect(api.started.first?.request.bedType == nil)
    }
}

@Suite struct PrintFilamentRulesTests {
    private func tray(_ ams: Int, attached: Int?, reported: Bool = true) -> PrintTray {
        PrintTray(key: TrayKey(amsID: ams, slotID: 0), label: "x", material: "PLA", subBrand: nil, colorHex: nil,
                  attachedExtruder: attached, extruderReported: reported)
    }

    @Test func `AMS units take their extruder from the report`() {
        let right = FilamentMeta(id: 1, type: "PLA", color: "", usedGrams: 0, usedMeters: 0, extruder: 0)
        let left = FilamentMeta(id: 2, type: "PLA", color: "", usedGrams: 0, usedMeters: 0, extruder: 1)
        #expect(PrintRules.block(tray(1, attached: 1), for: right, taken: []) == .otherExtruder)
        #expect(PrintRules.block(tray(1, attached: 1), for: left, taken: []) == nil)
        #expect(PrintRules.block(tray(0, attached: nil, reported: false), for: right, taken: []) == .extruderUnknown)
    }

    @Test func `trays read the extruder of the unit, shared stays unknown`() {
        let json = """
        {"print":{"ams":{"ams":[
          {"id":"0","info":"3","tray":[{"id":"0","tray_type":"PLA"}]},
          {"id":"1","info":"103","tray":[{"id":"0","tray_type":"PLA"}]},
          {"id":"2","info":"e03","tray":[{"id":"0","tray_type":"PLA"}]},
          {"id":"3","tray":[{"id":"0","tray_type":"PLA"}]}]}}}
        """
        let status = AMSStatus(print: try! JSONDecoder().decode(JSONValue.self, from: Data(json.utf8))["print"])
        let trays = PrintRules.trays(from: status)
        #expect(trays.map(\.extruder) == [0, 1, nil, nil])
        #expect(trays.map(\.extruderReported) == [true, true, false, false])
    }

    @Test func `colour distance matches the bridge threshold`() {
        #expect(!PrintRules.colorMismatch(filament: "#FF0000FF", tray: "FF1010FF"))
        #expect(PrintRules.colorMismatch(filament: "#FF0000FF", tray: "0000FFFF"))
        #expect(!PrintRules.colorMismatch(filament: "", tray: "0000FFFF"))
        #expect(!PrintRules.colorMismatch(filament: "#FF0000FF", tray: nil))
    }
}

@Suite @MainActor struct PrintNeededSideTests {
    @Test func `an unmapped filament names the nozzle side it needs`() async {
        let api = FakePrintAPI()
        api.previews = [PrintPreview(plate: 1, mapping: [], warnings: [PrintWarning(code: "no_match", filamentID: 1)], confirmToken: "t")]
        let model = makeModel(api)
        await model.load()
        let row = model.rows[0]
        let texts = model.warnings(for: row)
        #expect(texts.contains { $0.contains("right nozzle") })
        #expect(texts.contains(PrintText.warning(PrintWarning(code: "no_match"))))
        #expect(!texts.contains("Choose a spool for this filament."))
    }

    @Test func `the needed-side text lists AMS units and the external spool`() {
        let trays = [PrintTray(key: TrayKey(amsID: 1, slotID: 0), label: "B1", material: "PLA", subBrand: nil, colorHex: nil, attachedExtruder: 0)]
        let text = PrintRules.needsSpoolText(extruder: 0, trays: trays)
        #expect(text?.contains("AMS B") == true && text?.contains("external right") == true)
        #expect(PrintRules.needsSpoolText(extruder: -1, trays: trays) == nil)
    }
}
