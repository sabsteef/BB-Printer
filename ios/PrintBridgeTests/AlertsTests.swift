import Foundation
import Testing
@testable import PrintBridge

private func message(kind: String = "print_error", code: String = "07008011", severity: HMSMessage.Severity = .serious,
                     actions: [HMSAction] = []) -> HMSMessage {
    HMSMessage(kind: kind, code: code, wikiCode: code, severity: severity, text: nil, actions: actions)
}

@Suite struct HMSDecodingTests {
    @Test func `decodes a message without actions from an older bridge`() throws {
        let json = #"{"messages":[{"kind":"hms","code":"0500030000020070","wikiCode":"0500_0300_0002_0070","severity":"serious","text":"x"}]}"#
        let decoded = try JSONDecoder().decode(HMSResponse.self, from: Data(json.utf8))
        #expect(decoded.messages[0].actions.isEmpty && decoded.messages[0].text == "x")
    }

    @Test func `decodes listed actions and ignores malformed ones`() throws {
        let ok = #"{"kind":"hms","code":"A","wikiCode":"A","severity":"fatal","actions":[{"id":7,"kind":"ams_done","destructive":false},{"id":5,"destructive":true}]}"#
        let message = try JSONDecoder().decode(HMSMessage.self, from: Data(ok.utf8))
        #expect(message.actions.map(\.id) == [7, 5] && message.actions[1].destructive == true)
        let bad = #"{"kind":"hms","code":"A","wikiCode":"A","severity":"fatal","actions":"nope"}"#
        #expect(try JSONDecoder().decode(HMSMessage.self, from: Data(bad.utf8)).actions.isEmpty)
    }
}

@Suite struct HMSActionRequestTests {
    private func json(_ request: HMSActionRequest) throws -> String {
        let data = try JSONEncoder().encode(request)
        return String(decoding: try JSONSerialization.data(withJSONObject: JSONSerialization.jsonObject(with: data), options: [.sortedKeys]), as: UTF8.self)
    }

    @Test func `action id and dismiss bodies carry exactly one selector`() throws {
        let m = message(code: "0700200000010002")
        #expect(try json(.id(7, for: m)) == #"{"action_id":7,"code":"0700200000010002","kind":"print_error"}"#)
        #expect(try json(.dismiss(m)) == #"{"action":"dismiss","code":"0700200000010002","kind":"print_error"}"#)
    }

    @Test func `posts to the actions endpoint and maps a stale message to not found`() async throws {
        let server = StubServer()
        server.reply("/api/v1/hms/actions", json: #"{"status":"sent"}"#, status: 202)
        let client = server.client(server.config)
        try await client.perform(.id(5, for: message()))
        let request = try #require(server.requests(to: "/api/v1/hms/actions").first)
        #expect(request.httpMethod == "POST")

        server.reply("/api/v1/hms/actions", json: #"{"error":"x","code":"not_found"}"#, status: 404)
        await #expect(throws: BridgeError.notFound) { try await client.perform(.dismiss(message())) }

        server.reply("/api/v1/hms/actions", json: #"{"error":"x","code":"precondition_failed","reason":"printer_not_paused"}"#, status: 412)
        await #expect(throws: BridgeError.preconditionFailed(code: "printer_not_paused", message: "x")) {
            try await client.perform(.id(2, for: message()))
        }
    }
}

@Suite struct HMSActionPolicyTests {
    private func ids(_ options: [HMSActionOption]) -> [String] { options.map(\.id) }

    @Test func `paused AMS print error offers resume variants then stop`() {
        let options = HMSActionPolicy.options(for: message(code: "07008011"), jobState: .paused)
        #expect(ids(options) == ["id-2", "id-3", "id-4", "id-12", "id-5"])
        #expect(options.last?.isDestructive == true)
    }

    @Test func `paused non-AMS print error offers stop only`() {
        #expect(ids(HMSActionPolicy.options(for: message(code: "03004010"), jobState: .paused)) == ["id-5"])
    }

    @Test func `serious AMS hms entry offers done, resume and stop`() {
        let m = message(kind: "hms", code: "0700200000010002")
        #expect(ids(HMSActionPolicy.options(for: m, jobState: .paused)) == ["id-7", "id-34", "id-5"])
        let common = message(kind: "hms", code: "0700200000030002", severity: .common)
        #expect(HMSActionPolicy.options(for: common, jobState: .paused).isEmpty)
    }

    @Test func `nothing is offered while running`() {
        #expect(HMSActionPolicy.options(for: message(kind: "hms", code: "0700200000010002"), jobState: .running).isEmpty)
    }

    @Test(arguments: [(PrinterStatus.JobState.idle, true), (.finished, true), (.failed, true), (.paused, false), (.running, false)])
    func `dismiss only when the printer is not busy`(state: PrinterStatus.JobState, offered: Bool) {
        let options = HMSActionPolicy.options(for: message(code: "03004010"), jobState: state)
        #expect(options.contains { $0.kind == .dismiss } == offered)
    }

    @Test func `hms entries are never dismissable`() {
        #expect(HMSActionPolicy.options(for: message(kind: "hms", code: "0700200000010002"), jobState: .idle).isEmpty)
    }

    @Test func `bridge listed actions override the derived ones`() {
        let m = message(kind: "hms", code: "0300000000010001", actions: [HMSAction(id: 9, kind: nil, destructive: false)])
        #expect(ids(HMSActionPolicy.options(for: m, jobState: .running)) == ["id-9"])
        #expect(HMSActionPolicy.options(for: m, jobState: .running)[0].title == "Action 9")
    }

    @Test func `stop and abort are destructive and request ids are wired`() {
        #expect(HMSActionPolicy.option(id: 5).isDestructive && HMSActionPolicy.option(id: 51).isDestructive)
        #expect(!HMSActionPolicy.option(id: 2).isDestructive)
        let m = message()
        #expect(HMSActionPolicy.option(id: 7).request(for: m) == .id(7, for: m))
        #expect(HMSActionOption(kind: .dismiss, title: "", systemImage: "", isDestructive: false).request(for: m) == .dismiss(m))
    }
}

@Suite @MainActor struct AlertsModelTests {
    private func model(_ server: StubServer, token: String? = "dev") -> (AlertsModel, BridgeSession) {
        var config = server.config
        config.deviceToken = token
        let session = BridgeSession(config: config, persist: { _ in }, makeClient: { server.client($0) })
        return (AlertsModel(session: session, language: "nl"), session)
    }

    private let list = #"{"messages":[{"kind":"hms","code":"A","wikiCode":"A","severity":"info"},{"kind":"print_error","code":"B","wikiCode":"B","severity":"fatal"}]}"#

    @Test func `loads messages most severe first and asks for the language`() async throws {
        let server = StubServer()
        server.reply("/api/v1/hms", json: list)
        let (model, _) = model(server)
        await model.load()
        #expect(model.phase == .loaded && model.messages.map(\.code) == ["B", "A"])
        #expect(server.requests(to: "/api/v1/hms").first?.url?.query == "lang=nl")
    }

    @Test func `a failed first load shows the error, a failed refresh keeps the list`() async {
        let server = StubServer()
        server.reply("/api/v1/hms", json: #"{"error":"x","code":"not_configured"}"#, status: 409)
        let (model, _) = model(server)
        await model.load()
        guard case .failed = model.phase else { Issue.record("expected failed"); return }
        server.reply("/api/v1/hms", json: list)
        await model.load()
        server.reply("/api/v1/hms", json: #"{"error":"x","code":"not_configured"}"#, status: 409)
        await model.load()
        #expect(model.phase == .loaded && model.messages.count == 2)
    }

    @Test func `a sent action reports success and refreshes the list`() async {
        let server = StubServer()
        server.reply("/api/v1/hms", json: list)
        server.reply("/api/v1/hms/actions", json: #"{"status":"sent"}"#, status: 202)
        let (model, _) = model(server)
        await model.load()
        await model.perform(HMSActionPolicy.option(id: 5), on: model.messages[0])
        #expect(model.feedback == .sent("Command sent."))
        #expect(server.requests(to: "/api/v1/hms").count == 2)
        #expect(server.requests(to: "/api/v1/hms/actions").first?.value(forHTTPHeaderField: "X-Device-Token") == "dev")
    }

    @Test func `a refusal becomes Dutch feedback`() async {
        let server = StubServer()
        server.reply("/api/v1/hms", json: list)
        server.reply("/api/v1/hms/actions",
                     json: #"{"error":"x","code":"precondition_failed","reason":"printer_not_paused"}"#, status: 412)
        let (model, _) = model(server)
        await model.load()
        await model.perform(HMSActionPolicy.option(id: 2), on: model.messages[0])
        #expect(model.feedback == .failed(RefusalText.reasons["printer_not_paused"]!))
    }

    @Test func `a login error opens the login sheet instead of feedback`() async {
        let server = StubServer()
        server.reply("/api/v1/hms", json: list)
        server.reply("/api/v1/hms/actions", json: #"{"error":"x","code":"login_required"}"#, status: 401)
        let (model, session) = model(server)
        await model.load()
        await model.perform(HMSActionPolicy.dismissOption, on: model.messages[0])
        #expect(model.feedback == nil && session.isPresentingLogin)
    }
}

@Suite @MainActor struct AMSControlModelTests {
    @Test func `load sends the external extruder and reports success`() async throws {
        let server = StubServer()
        server.reply("/api/v1/commands", json: #"{"status":"sent"}"#, status: 202)
        var config = server.config
        config.deviceToken = "dev"
        let session = BridgeSession(config: config, persist: { _ in }, makeClient: { server.client($0) })
        let model = AMSControlModel(session: session)
        await model.load(amsID: 254, slotID: 0, extruder: 1)
        #expect(model.outcome == .sent("Loading started."))
        let body = try #require(server.requests(to: "/api/v1/commands").first?.httpBodyStreamData)
        #expect(String(decoding: body, as: UTF8.self).contains("\"extruder\":1"))
    }

    @Test func `a refused dry start returns false with Dutch text`() async {
        let server = StubServer()
        server.reply("/api/v1/commands",
                     json: #"{"error":"x","code":"precondition_failed","reason":"loaded_material_unknown"}"#, status: 412)
        var config = server.config
        config.deviceToken = "dev"
        let session = BridgeSession(config: config, persist: { _ in }, makeClient: { server.client($0) })
        let model = AMSControlModel(session: session)
        let ok = await model.startDrying(amsID: 0, filament: "PLA", tempC: 50, hours: 4)
        #expect(!ok && model.outcome == .failed(RefusalText.reasons["loaded_material_unknown"]!))
    }
}

private extension URLRequest {
    /// The body of a stubbed request; URLSession moves httpBody into a stream.
    var httpBodyStreamData: Data? {
        if let httpBody { return httpBody }
        guard let stream = httpBodyStream else { return nil }
        stream.open()
        defer { stream.close() }
        var data = Data()
        var buffer = [UInt8](repeating: 0, count: 1024)
        while stream.hasBytesAvailable {
            let count = stream.read(&buffer, maxLength: buffer.count)
            if count <= 0 { break }
            data.append(buffer, count: count)
        }
        return data
    }
}
