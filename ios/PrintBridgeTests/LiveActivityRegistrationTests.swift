import Foundation
import Testing
@testable import PrintBridge

@MainActor private func makeSession(_ server: StubServer, trusted: Bool = true) -> BridgeSession {
    var config = server.config
    config.deviceToken = trusted ? "device-token" : nil
    return BridgeSession(config: config, persist: { _ in }, makeClient: { server.client($0) })
}

private func bodyJSON(_ request: URLRequest) -> [String: String] {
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
    return (try? JSONDecoder().decode([String: String].self, from: data)) ?? [:]
}

@Suite @MainActor struct LiveActivityRegistrationTests {
    @Test func hexEncodesTheToken() {
        #expect(LiveActivityRegistrar.hex(Data([0x00, 0xAB, 0x0F, 0xFF])) == "00ab0fff")
    }

    @Test func registersAStartTokenWithTheDeviceToken() async throws {
        let server = StubServer()
        server.reply("/api/v1/live-activities/tokens", json: "{}")
        let ok = await LiveActivityRegistrar(session: makeSession(server)).register(kind: "start", token: Data([1, 2, 255]))
        #expect(ok)
        let request = try #require(server.requests(to: "/api/v1/live-activities/tokens").first)
        #expect(request.httpMethod == "POST")
        #expect(request.value(forHTTPHeaderField: "X-Device-Token") == "device-token")
        let body = bodyJSON(request)
        #expect(body["kind"] == "start" && body["token"] == "0102ff")
        #expect(body["activity_id"] == nil)
    }

    @Test func updateTokenCarriesTheActivityID() async throws {
        let server = StubServer()
        server.reply("/api/v1/live-activities/tokens", json: "{}")
        await LiveActivityRegistrar(session: makeSession(server)).register(kind: "update", token: Data([9]), activityID: "ACT-1")
        let body = bodyJSON(try #require(server.requests(to: "/api/v1/live-activities/tokens").first))
        #expect(body["kind"] == "update" && body["activity_id"] == "ACT-1")
    }

    @Test func withoutLoginNothingIsSent() async {
        let server = StubServer()
        let registrar = LiveActivityRegistrar(session: makeSession(server, trusted: false))
        #expect(await registrar.register(kind: "start", token: Data([1])) == false)
        #expect(await registrar.unregister(activityID: "x") == false)
        #expect(server.requests(to: "/api/v1/live-activities/tokens").isEmpty)
    }

    @Test func aFailingBridgeIsSwallowed() async {
        let server = StubServer()
        server.reply("/api/v1/live-activities/tokens", json: #"{"error":"boom"}"#, status: 500)
        #expect(await LiveActivityRegistrar(session: makeSession(server)).register(kind: "start", token: Data([1])) == false)
    }

    @Test func unregisterDeletesByActivityID() async throws {
        let server = StubServer()
        server.reply("/api/v1/live-activities/tokens/ACT-1", json: "{}")
        #expect(await LiveActivityRegistrar(session: makeSession(server)).unregister(activityID: "ACT-1"))
        let request = try #require(server.requests(to: "/api/v1/live-activities/tokens/ACT-1").first)
        #expect(request.httpMethod == "DELETE")
        #expect(request.value(forHTTPHeaderField: "X-Device-Token") == "device-token")
    }
}

@Suite @MainActor struct LiveActivitySettingsModelTests {
    private let pem = Data("-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n".utf8)

    private func model(_ server: StubServer, trusted: Bool = true, team: String = "") -> LiveActivitySettingsModel {
        LiveActivitySettingsModel(session: makeSession(server, trusted: trusted), bundleID: "com.test.app",
                                  teamID: team, environment: .development)
    }

    @Test func keyIDComesFromTheFileName() {
        #expect(LiveActivitySettingsModel.keyID(fromFilename: "AuthKey_ABCDE12345.p8") == "ABCDE12345")
        #expect(LiveActivitySettingsModel.keyID(fromFilename: "AuthKey_short.p8") == nil)
        #expect(LiveActivitySettingsModel.keyID(fromFilename: "other.p8") == nil)
    }

    @Test func importRejectsBadFiles() {
        let m = model(StubServer())
        #expect(throws: LiveActivitySettingsModel.InputError.keyFile) { try m.importKey(Data("hello".utf8), fileName: "a.p8") }
        #expect(throws: LiveActivitySettingsModel.InputError.tooLarge) {
            try m.importKey(Data(count: LiveActivitySettingsModel.maxKeyBytes + 1), fileName: "a.p8")
        }
        #expect(throws: LiveActivitySettingsModel.InputError.unreadable) { try m.importKey(Data([0xFF, 0xFE]), fileName: "a.p8") }
        #expect(!m.hasKeyFile)
    }

    @Test func importPrefillsKeyID() throws {
        let m = model(StubServer())
        try m.importKey(pem, fileName: "AuthKey_ABCDE12345.p8")
        #expect(m.hasKeyFile && m.keyID == "ABCDE12345" && m.keyFileName == "AuthKey_ABCDE12345.p8")
    }

    @Test func saveSendsTheUploadAndForgetsTheKey() async throws {
        let server = StubServer()
        server.reply("/api/v1/settings/apns", json: #"{"configured":true,"key_id":"ABCDE12345","team_id":"TEAM123456","bundle_id":"com.test.app","environment":"sandbox"}"#)
        let m = model(server, team: "TEAM123456")
        try m.importKey(pem, fileName: "AuthKey_ABCDE12345.p8")
        await m.save()
        let put = try #require(server.requests(to: "/api/v1/settings/apns").first { $0.httpMethod == "PUT" })
        let body = bodyJSON(put)
        #expect(body["key_id"] == "ABCDE12345" && body["team_id"] == "TEAM123456")
        #expect(body["bundle_id"] == "com.test.app" && body["environment"] == "sandbox")
        #expect(body["p8"]?.contains("BEGIN PRIVATE KEY") == true)
        #expect(!m.hasKeyFile)
        #expect(m.message?.isError == false)
        #expect(m.isConfigured && m.statusText == "Active (Development)")
    }

    @Test func saveValidatesIDsBeforeSending() async throws {
        let server = StubServer()
        let m = model(server, team: "bad")
        try m.importKey(pem, fileName: "x.p8")
        m.keyID = "ABCDE12345"
        await m.save()
        #expect(m.message?.isError == true)
        #expect(server.requests(to: "/api/v1/settings/apns").isEmpty)
    }

    @Test func saveNeedsALogin() throws {
        let m = model(StubServer(), trusted: false)
        try m.importKey(pem, fileName: "AuthKey_ABCDE12345.p8")
        #expect(!m.canSave)
    }

    @Test func deleteCallsTheBridge() async throws {
        let server = StubServer()
        server.reply("/api/v1/settings/apns", json: #"{"configured":false}"#)
        let m = model(server)
        await m.delete()
        #expect(server.requests(to: "/api/v1/settings/apns").contains { $0.httpMethod == "DELETE" })
        #expect(m.statusText == "Not configured")
    }

    @Test func loadPrefillsFromTheBridge() async {
        let server = StubServer()
        server.reply("/api/v1/settings/apns", json: #"{"configured":true,"key_id":"ABCDE12345","team_id":"TEAM123456","environment":"production"}"#)
        let m = model(server)
        await m.load()
        #expect(m.keyID == "ABCDE12345" && m.teamID == "TEAM123456" && m.environment == .production)
    }

    @Test func mismatchWarningFollowsTheBridgeFlag() async {
        let server = StubServer()
        server.reply("/api/v1/settings/apns", json: #"{"configured":true,"environment":"production","environment_mismatch_suspected":true}"#)
        let m = model(server)
        #expect(m.environmentWarning == nil)
        await m.load()
        #expect(m.environmentWarning?.contains("choose Development") == true)
    }

    @Test func emptyBodiesFrom204AreAccepted() async {
        let server = StubServer()
        server.reply("/api/v1/live-activities/tokens", LiveActivityTestReply.noContent)
        #expect(await LiveActivityRegistrar(session: makeSession(server)).register(kind: "start", token: Data([1])))
    }

    @Test func teamIDFromAnUnexpandedBuildSettingIsIgnored() {
        #expect(LiveActivitySettingsModel.appTeamID(bundle: .main).contains("$") == false)
    }
}

private enum LiveActivityTestReply { static let noContent = StubServer.Reply(status: 204) }
