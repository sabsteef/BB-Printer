import Foundation
import Testing
@testable import PrintBridge

@MainActor private func makeSession(_ server: StubServer, trusted: Bool = true) -> BridgeSession {
    var config = server.config
    config.deviceToken = trusted ? "device-token" : nil
    return BridgeSession(config: config, persist: { _ in }, makeClient: { server.client($0) })
}

private func bodyObject(_ request: URLRequest) -> [String: Any] {
    let data = request.httpBody ?? request.httpBodyStream.flatMap { stream -> Data? in
        stream.open(); defer { stream.close() }
        var out = Data(); var buffer = [UInt8](repeating: 0, count: 1024)
        while stream.hasBytesAvailable {
            let n = stream.read(&buffer, maxLength: buffer.count)
            if n <= 0 { break }
            out.append(buffer, count: n)
        }
        return out
    } ?? Data()
    return (try? JSONSerialization.jsonObject(with: data) as? [String: Any]) ?? [:]
}

private let viewJSON = """
{"configured":true,"server":"https://ntfy.example.com","topic":"printbridge","token_set":true,"default_priority":4,
"events":{"print_started":false,"print_finished":true,"print_failed":true,"print_paused":true,"hms_error":true,
"hms_warning":false,"filament_runout":true,"new_device":true,"lockout":false},"attach_snapshot_on_finish":true}
"""

@Suite struct NtfyDecodingTests {
    @Test func decodesTheBridgeView() throws {
        let s = try JSONDecoder().decode(NtfySettings.self, from: Data(viewJSON.utf8))
        #expect(s.configured && s.tokenSet && s.defaultPriority == 4 && s.attachSnapshotOnFinish)
        #expect(s.server == "https://ntfy.example.com" && s.topic == "printbridge")
        #expect(s.events.printPaused && !s.events.printStarted && !s.events.lockout)
    }

    @Test func tokenIsOmittedClearedOrSet() throws {
        func token(_ change: NtfyTokenChange) throws -> Any? {
            let up = NtfyUpload(server: "https://a", topic: "t", token: change, defaultPriority: 3, events: NtfyEvents(),
                                attachSnapshotOnFinish: false)
            let obj = try JSONSerialization.jsonObject(with: JSONEncoder().encode(up)) as? [String: Any]
            return obj?["token"]
        }
        #expect(try token(.keep) == nil)
        #expect(try token(.clear) as? String == "")
        #expect(try token(.set("abc")) as? String == "abc")
    }

    @Test func uploadUsesSnakeCaseKeys() throws {
        let up = NtfyUpload(server: "https://a", topic: "t", token: .keep, defaultPriority: 2, events: NtfyEvents(),
                            attachSnapshotOnFinish: true)
        let obj = try #require(try JSONSerialization.jsonObject(with: JSONEncoder().encode(up)) as? [String: Any])
        #expect(obj["default_priority"] as? Int == 2 && obj["attach_snapshot_on_finish"] as? Bool == true)
        #expect(obj["language"] as? String == AppLanguage.code)
        let events = try #require(obj["events"] as? [String: Bool])
        #expect(Set(events.keys) == ["print_started", "print_finished", "print_failed", "print_paused", "hms_error",
                                     "hms_warning", "filament_runout", "new_device", "lockout"])
    }

    @Test func everyEventHasARow() {
        #expect(NtfySettingsModel.eventRows.count == 9)
    }
}

@Suite @MainActor struct NtfySettingsModelTests {
    private func model(_ server: StubServer, trusted: Bool = true) -> NtfySettingsModel {
        NtfySettingsModel(session: makeSession(server, trusted: trusted))
    }

    @Test func serverAndTopicValidation() {
        #expect(NtfySettingsModel.normalizedServer(" https://ntfy.example.com/ ") == "https://ntfy.example.com")
        #expect(NtfySettingsModel.normalizedServer("http://10.0.0.5:8080") == "http://10.0.0.5:8080")
        #expect(NtfySettingsModel.normalizedServer("ntfy.example.com") == nil)
        #expect(NtfySettingsModel.normalizedServer("ftp://x.example") == nil)
        #expect(NtfySettingsModel.isValidTopic("print_bridge-1"))
        #expect(!NtfySettingsModel.isValidTopic(""))
        #expect(!NtfySettingsModel.isValidTopic("a b"))
        #expect(!NtfySettingsModel.isValidTopic(String(repeating: "a", count: 65)))
    }

    @Test func loadFillsTheFormWithoutAToken() async {
        let server = StubServer()
        server.reply("/api/v1/settings/ntfy", json: viewJSON)
        let m = model(server)
        await m.load()
        #expect(m.server == "https://ntfy.example.com" && m.topic == "printbridge" && m.defaultPriority == 4)
        #expect(m.tokenSet && m.tokenInput.isEmpty && m.statusText == "Active")
        #expect(m.attachSnapshot && m.events.printPaused)
    }

    @Test func saveKeepsTheTokenWhenTheFieldIsEmpty() async throws {
        let server = StubServer()
        server.reply("/api/v1/settings/ntfy", json: viewJSON)
        let m = model(server)
        m.server = "https://ntfy.example.com/"
        m.topic = "printbridge"
        await m.save()
        let put = try #require(server.requests(to: "/api/v1/settings/ntfy").first { $0.httpMethod == "PUT" })
        let body = bodyObject(put)
        #expect(body["token"] == nil && body["server"] as? String == "https://ntfy.example.com")
        #expect(put.value(forHTTPHeaderField: "X-Device-Token") == "device-token")
        #expect(m.message?.isError == false)
    }

    @Test func saveSendsANewTokenOnceAndForgetsIt() async throws {
        let server = StubServer()
        server.reply("/api/v1/settings/ntfy", json: viewJSON)
        let m = model(server)
        m.server = "https://ntfy.example.com"
        m.topic = "printbridge"
        m.tokenInput = "tk_secret"
        await m.save()
        let put = try #require(server.requests(to: "/api/v1/settings/ntfy").first { $0.httpMethod == "PUT" })
        #expect(bodyObject(put)["token"] as? String == "tk_secret")
        #expect(m.tokenInput.isEmpty)
    }

    @Test func removeTokenSendsAnEmptyString() async throws {
        let server = StubServer()
        server.reply("/api/v1/settings/ntfy", json: viewJSON.replacing("\"token_set\":true", with: "\"token_set\":false"))
        let m = model(server)
        m.server = "https://ntfy.example.com"
        m.topic = "printbridge"
        await m.removeToken()
        let put = try #require(server.requests(to: "/api/v1/settings/ntfy").first { $0.httpMethod == "PUT" })
        #expect(bodyObject(put)["token"] as? String == "")
        #expect(!m.tokenSet)
    }

    @Test func invalidInputIsRejectedBeforeSending() async {
        let server = StubServer()
        let m = model(server)
        m.server = "ntfy.example.com"
        m.topic = "ok"
        await m.save()
        #expect(m.message?.isError == true)
        m.server = "https://ntfy.example.com"
        m.topic = "not ok"
        await m.save()
        #expect(m.message?.text == NtfySettingsModel.InputError.topic.errorDescription)
        #expect(server.requests(to: "/api/v1/settings/ntfy").isEmpty)
    }

    @Test func testButtonPostsToTheTestRoute() async throws {
        let server = StubServer()
        server.reply("/api/v1/settings/ntfy", json: viewJSON)
        server.reply("/api/v1/settings/ntfy/test", StubServer.Reply(status: 204))
        let m = model(server)
        await m.load()
        await m.sendTest()
        #expect(try #require(server.requests(to: "/api/v1/settings/ntfy/test").first).httpMethod == "POST")
        #expect(m.message?.isError == false)
    }

    @Test func aBridgeErrorBecomesAnInlineMessage() async {
        let server = StubServer()
        server.reply("/api/v1/settings/ntfy", json: viewJSON)
        server.reply("/api/v1/settings/ntfy/test", json: #"{"error":"the ntfy server did not accept the message","code":"notify_failed"}"#, status: 502)
        let m = model(server)
        await m.load()
        await m.sendTest()
        #expect(m.message?.isError == true)
    }

    @Test func deleteResetsTheForm() async {
        let server = StubServer()
        server.reply("/api/v1/settings/ntfy", json: viewJSON)
        let m = model(server)
        await m.load()
        server.reply("/api/v1/settings/ntfy", StubServer.Reply(status: 204))
        await m.delete()
        #expect(!m.isConfigured && m.server.isEmpty && m.statusText == "Not configured")
    }

    @Test func withoutLoginNothingCanBeSaved() {
        let m = model(StubServer(), trusted: false)
        #expect(!m.canSave && !m.canTest)
    }

    @Test func loadSendsTheDeviceTokenAndSkipsWithoutLogin() async throws {
        let server = StubServer()
        server.reply("/api/v1/settings/ntfy", json: viewJSON)
        await model(server).load()
        #expect(try #require(server.requests(to: "/api/v1/settings/ntfy").first).value(forHTTPHeaderField: "X-Device-Token") == "device-token")

        let other = StubServer()
        let m = model(other, trusted: false)
        await m.load()
        #expect(other.requests(to: "/api/v1/settings/ntfy").isEmpty)
        #expect(m.loginHint == "Sign in to set up notifications")
    }

    @Test func changingTheServerNeedsTheTokenAgain() async {
        let server = StubServer()
        server.reply("/api/v1/settings/ntfy", json: viewJSON)
        let m = model(server)
        await m.load()
        m.server = "https://other.example.com"
        await m.save()
        #expect(m.message?.text == "re-enter the token when using a different server address" && m.message?.isError == true)
        #expect(server.requests(to: "/api/v1/settings/ntfy").allSatisfy { $0.httpMethod == "GET" })
        m.tokenInput = "tk_new"
        await m.save()
        #expect(server.requests(to: "/api/v1/settings/ntfy").contains { $0.httpMethod == "PUT" })
    }
}
