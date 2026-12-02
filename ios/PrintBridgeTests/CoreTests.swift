import Foundation
import Testing
@testable import PrintBridge

private nonisolated let token = String(repeating: "t", count: 64)

@Suite struct PairingCodeTests {
    @Test func `parses raw JSON with Cloudflare service token`() throws {
        let code = #"{"url":"https://h2d.example.com","token":"\#(token)","cf_id":"id.access","cf_secret":"s3cret"}"#
        let config = try BridgeConfig.fromPairingCode(code)
        #expect(config.baseURL.absoluteString == "https://h2d.example.com")
        #expect(config.accessClientID == "id.access")
        #expect(config.token == token)
    }

    @Test func `parses base64 and allows plain http on the local network`() throws {
        let json = #"{"url":"http://192.168.1.20:8080","token":"\#(token)"}"#
        let config = try BridgeConfig.fromPairingCode(Data(json.utf8).base64EncodedString())
        #expect(config.accessClientID.isEmpty)
    }

    @Test(arguments: [
        (#"not a code"#, BridgeConfig.PairingError.unreadable),
        (#"{"url":"http://h2d.example.com","token":"\#(token)"}"#, .insecureURL),
        (#"{"url":"https://h2d.example.com","token":"short"}"#, .missingToken),
        (#"{"url":"https://h2d.example.com","token":"\#(token)","cf_id":"only-id"}"#, .incompleteAccessToken),
        (#"{"url":"nope","token":"\#(token)"}"#, .invalidURL),
    ])
    func `rejects invalid pairing codes`(code: String, expected: BridgeConfig.PairingError) {
        #expect(throws: expected) { try BridgeConfig.fromPairingCode(code) }
    }
}

@Suite struct PrinterStatusTests {
    private func status(_ json: String) throws -> PrinterStatus {
        PrinterStatus(state: try JSONDecoder().decode(JSONValue.self, from: Data(json.utf8)))
    }

    @Test func `reads job, progress, temperatures and lights from an H2D report`() throws {
        let s = try status("""
        {"print":{"gcode_state":"RUNNING","subtask_name":"Tray v2","mc_percent":47,"mc_remaining_time":388,
        "layer_num":90,"total_layer_num":177,"nozzle_temper":198.4,"nozzle_target_temper":200,
        "bed_temper":70,"bed_target_temper":0,"spd_lvl":2,"hms":[{"attr":1,"code":2}],
        "lights_report":[{"node":"chamber_light","mode":"on"},{"node":"work_light","mode":"flashing"}]}}
        """)
        #expect(s.jobState == .running)
        #expect(s.jobName == "Tray v2")
        #expect(s.percent == 47 && s.remainingMinutes == 388)
        #expect(s.layer == 90 && s.totalLayers == 177)
        #expect(s.extruders.first?.temperature == .init(current: 198.4, target: 200))
        #expect(s.bed == .init(current: 70, target: nil))
        #expect(s.chamberLightOn == true)
        #expect(s.speedLevel == .standard)
        #expect(s.errorCount == 1)
    }

    @Test func `a pause changes the problem signature`() throws {
        let running = try status(#"{"print":{"gcode_state":"RUNNING","hms":[{"attr":1,"code":2}]}}"#)
        let paused = try status(#"{"print":{"gcode_state":"PAUSE","hms":[{"attr":1,"code":2}]}}"#)
        #expect(running.problemSignature != paused.problemSignature)
    }

    @Test func `shows the loading progress while the printer prepares`() throws {
        let preparing = try status(#"{"print":{"gcode_state":"PREPARE","mc_percent":0,"gcode_file_prepare_percent":"82"}}"#)
        #expect(preparing.shownPercent == 82 && preparing.percent == 0)
        let running = try status(#"{"print":{"gcode_state":"RUNNING","mc_percent":3,"gcode_file_prepare_percent":"100"}}"#)
        #expect(running.shownPercent == 3)
        #expect(try status(#"{"print":{"gcode_state":"PREPARE","mc_percent":0}}"#).shownPercent == 0)
        #expect(try status(#"{"print":{"gcode_state":"PREPARE","gcode_file_prepare_percent":"250"}}"#).shownPercent == 100)
    }

    @Test(arguments: [(2, 0), (33042, 1)])
    func `reads both H2D extruders from packed temperatures`(extruderState: Int, active: Int) throws {
        // Real values from an H2D: temp = target << 16 | current.
        let s = try status("""
        {"print":{"nozzle_temper":208,"nozzle_target_temper":25,"device":{"extruder":{"state":\(extruderState),
        "info":[{"id":0,"temp":16056565},{"id":1,"temp":1638607}]}}}}
        """)
        #expect(s.extruders.map(\.id) == [0, 1])
        #expect(s.extruders[0].temperature == .init(current: 245, target: 245))
        #expect(s.extruders[1].temperature == .init(current: 207, target: 25))
        #expect(s.extruders.filter(\.isActive).map(\.id) == [active])
    }

    @Test func `single-nozzle printers fall back to the legacy fields`() throws {
        let s = try status(#"{"print":{"nozzle_temper":220,"nozzle_target_temper":220}}"#)
        #expect(s.extruders.count == 1)
        #expect(s.extruders[0].temperature == .init(current: 220, target: 220))
        #expect(s.extruders[0].isActive)
    }

    @Test func `tolerates an empty or partial report`() throws {
        let s = try status(#"{"print":{"gcode_state":"weird_state"}}"#)
        #expect(s.jobState == .other("WEIRD_STATE"))
        #expect(s.percent == nil && s.extruders.isEmpty && s.chamberLightOn == nil)
        #expect(try status("{}").jobState == .idle)
    }
}

@Suite struct ProtocolTests {
    @Test func `SSE parser returns data payloads only`() {
        let parser = SSEParser()
        #expect(parser.payload(fromLine: "data: {\"a\":1}") == "{\"a\":1}")
        #expect(parser.payload(fromLine: "data:{}") == "{}")
        #expect(parser.payload(fromLine: ": ping") == nil)
        #expect(parser.payload(fromLine: "event: state") == nil)
    }

    @Test func `requests carry bridge token and Cloudflare Access headers`() throws {
        let config = BridgeConfig(baseURL: URL(string: "https://h2d.example.com")!,
                                  accessClientID: "cid", accessClientSecret: "csec", token: token)
        let request = BridgeClient(config: config).makeRequest("api/v1/commands", method: "POST",
                                                               body: try PrinterCommand.speed(.sport).body())
        #expect(request.url?.absoluteString == "https://h2d.example.com/api/v1/commands")
        #expect(request.value(forHTTPHeaderField: "Authorization") == "Bearer \(token)")
        #expect(request.value(forHTTPHeaderField: "CF-Access-Client-Id") == "cid")
        #expect(request.value(forHTTPHeaderField: "CF-Access-Client-Secret") == "csec")
        let body = try JSONDecoder().decode(JSONValue.self, from: try #require(request.httpBody))
        #expect(body["params"]?["level"]?.int == 3)
    }

    @Test func `no Cloudflare headers when the bridge is reached directly`() {
        let config = BridgeConfig(baseURL: URL(string: "http://192.168.1.20:8080")!,
                                  accessClientID: "", accessClientSecret: "", token: token)
        let headers = BridgeClient(config: config).authHeaders
        #expect(headers.keys.sorted() == ["Authorization"])
    }
}
