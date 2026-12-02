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

private let fp = String(repeating: "ab", count: 32)

private func reply(_ server: StubServer, _ path: String, status: Int, code: String, reason: String) {
    server.reply(path, json: #"{"error":"x","code":"\#(code)","reason":"\#(reason)"}"#, status: status)
}

@Suite struct ManagementClientTests {
    @Test func decodesDevicesWithAndWithoutFractionalSeconds() throws {
        let json = """
        {"devices":[{"id":"aaaaaaaaaaaa","name":"iPhone","created":"2026-11-30T10:00:00.123456789Z",
        "last_seen":"2026-11-30T10:05:00Z","method":"sso","current":true}]}
        """
        struct Reply: Decodable { let devices: [BridgeDevice] }
        let list = try BridgeClient.managementDecoder.decode(Reply.self, from: Data(json.utf8)).devices
        #expect(list.count == 1 && list[0].current && list[0].methodText == "SSO")
        #expect(list[0].lastSeen.timeIntervalSince(list[0].created) > 290)
    }

    @Test func devicesRequestCarriesTheDeviceTokenOnGet() async throws {
        let server = StubServer()
        server.reply("/api/v1/devices", json: #"{"devices":[]}"#)
        var config = server.config
        config.deviceToken = "device-token"
        _ = try await server.client(config).devices()
        #expect(server.requests(to: "/api/v1/devices").first?.value(forHTTPHeaderField: "X-Device-Token") == "device-token")
    }

    @Test func revokeUsesDelete() async throws {
        let server = StubServer()
        server.reply("/api/v1/devices/aaaaaaaaaaaa", StubServer.Reply(status: 204))
        try await server.client(server.config).revokeDevice(id: "aaaaaaaaaaaa")
        #expect(server.requests(to: "/api/v1/devices/aaaaaaaaaaaa").first?.httpMethod == "DELETE")
    }

    @Test(arguments: [
        ("access_code_rejected", ManagementError.accessCodeRejected), ("cert_changed", .certChanged),
        ("unreachable", .unreachable), ("too_short", .tooShort), ("not_local_account", .notLocalAccount),
        ("same_as_current", .sameAsCurrent),
    ])
    func mapsBridgeReasons(reason: String, expected: ManagementError) async {
        let server = StubServer()
        reply(server, "/api/v1/printer/check", status: 422, code: "invalid_request", reason: reason)
        await #expect(throws: expected) {
            try await server.client(server.config).checkPrinter(host: "10.0.0.5", serial: "S", accessCode: "", fingerprint: nil)
        }
    }

    @Test func unknownReasonFallsBackToBridgeError() async {
        let server = StubServer()
        server.reply("/api/v1/users/me/password", json: #"{"error":"x","code":"invalid_credentials"}"#, status: 401)
        await #expect(throws: BridgeError.invalidCredentials) {
            try await server.client(server.config).changePassword(current: "a", new: "b", revokeOtherDevices: false)
        }
    }

    @Test func setPrinterOmitsEmptyCodeAndSendsPin() async throws {
        let server = StubServer()
        server.reply("/api/v1/printer", json: #"{"configured":true}"#)
        try await server.client(server.config).setPrinter(host: "10.0.0.5", serial: "0948AB123456789", accessCode: "", pinSHA256: fp)
        let body = try #require(server.requests(to: "/api/v1/printer").first.map(bodyObject))
        #expect(body["access_code"] == nil && body["pin_sha256"] as? String == fp)
    }

    @Test func printerSettingsDecodeAccessCodeFlag() throws {
        let s = try JSONDecoder().decode(PrinterSettings.self, from: Data(#"{"configured":true,"host":"h","access_code_set":true}"#.utf8))
        #expect(s.accessCodeSet == true)
    }
}

@Suite @MainActor struct PrinterSettingsModelTests {
    private func fill(_ m: PrinterSettingsModel, code: String = "Ab12Cd34") {
        m.host = "10.0.0.5"; m.serial = "0948AB123456789"; m.accessCode = code
    }

    @Test func validation() {
        let ok = PrinterSettingsModel.Inputs(host: "10.0.0.5", serial: "0948AB123456789", accessCode: "Ab12Cd34")
        #expect(PrinterSettingsModel.validationProblem(ok, codeStored: false) == nil)
        var bad = ok; bad.host = ""
        #expect(PrinterSettingsModel.validationProblem(bad, codeStored: false) != nil)
        bad = ok; bad.serial = "short"
        #expect(PrinterSettingsModel.validationProblem(bad, codeStored: false) != nil)
        bad = ok; bad.accessCode = ""
        #expect(PrinterSettingsModel.validationProblem(bad, codeStored: false) != nil)
        #expect(PrinterSettingsModel.validationProblem(bad, codeStored: true) == nil)
        bad.accessCode = "123"
        #expect(PrinterSettingsModel.validationProblem(bad, codeStored: true) != nil)
    }

    @Test func hostChangeNeedsAFreshAccessCode() async {
        let server = StubServer()
        server.reply("/api/v1/printer", json: #"{"configured":true,"host":"10.0.0.5","serial":"0948AB123456789","access_code_set":true}"#)
        let model = PrinterSettingsModel(session: makeSession(server))
        await model.load()
        #expect(model.keepsStoredCode && model.isValid)
        model.host = "10.0.0.99"
        #expect(!model.keepsStoredCode && !model.isValid)
        model.accessCode = "Ab12Cd34"
        #expect(model.isValid)
    }

    @Test func fingerprintFormatting() {
        let text = PrinterSettingsModel.formatted(fingerprint: fp)
        let lines = text.split(separator: "\n")
        #expect(lines.count == 2 && lines[0].hasPrefix("AB:AB:") && lines[0].split(separator: ":").count == 16)
    }

    @Test func matchingPinVerifiesWithoutAskingAndAllowsSave() async {
        let server = StubServer()
        server.reply("/api/v1/printer/check", json: #"{"fingerprint":"\#(fp)","pin_state":"match","access_code_ok":true}"#)
        server.reply("/api/v1/printer", json: #"{"configured":true}"#)
        let model = PrinterSettingsModel(session: makeSession(server))
        fill(model)
        #expect(!model.canSave)
        await model.testConnection()
        #expect(model.pending == nil && model.canSave && model.message?.isError == false)
        await model.save()
        let put = server.requests(to: "/api/v1/printer").first { $0.httpMethod == "PUT" }
        let body = put.map(bodyObject) ?? [:]
        #expect(body["pin_sha256"] as? String == fp && body["access_code"] as? String == "Ab12Cd34")
        #expect(model.accessCode.isEmpty && model.accessCodeSet)
    }

    @Test func newCertificateNeedsExplicitConfirmBeforeTheCodeIsSent() async {
        let server = StubServer()
        server.reply("/api/v1/printer/check", json: #"{"fingerprint":"\#(fp)","pin_state":"new_host","access_code_ok":false}"#)
        let model = PrinterSettingsModel(session: makeSession(server))
        fill(model)
        await model.testConnection()
        #expect(model.pending?.fingerprint == fp && !model.canSave)
        let first = server.requests(to: "/api/v1/printer/check").map(bodyObject)
        #expect(first.count == 1 && first[0]["access_code"] == nil && first[0]["fingerprint"] == nil)
        await model.confirmCertificate()
        let all = server.requests(to: "/api/v1/printer/check").map(bodyObject)
        #expect(all.count == 2 && all[1]["fingerprint"] as? String == fp && all[1]["access_code"] as? String == "Ab12Cd34")
        #expect(model.pending == nil && model.canSave)
    }

    @Test func rejectingTheCertificateSavesNothing() async {
        let server = StubServer()
        server.reply("/api/v1/printer/check", json: #"{"fingerprint":"\#(fp)","pin_state":"mismatch","access_code_ok":false}"#)
        let model = PrinterSettingsModel(session: makeSession(server))
        fill(model)
        await model.testConnection()
        model.rejectCertificate()
        #expect(model.pending == nil && !model.canSave && model.message?.isError == true)
    }

    @Test func editingAfterTestRequiresANewTest() async {
        let server = StubServer()
        server.reply("/api/v1/printer/check", json: #"{"fingerprint":"\#(fp)","pin_state":"match","access_code_ok":true}"#)
        let model = PrinterSettingsModel(session: makeSession(server))
        fill(model)
        await model.testConnection()
        #expect(model.canSave)
        model.host = "10.0.0.6"
        #expect(!model.canSave)
    }

    @Test func wrongAccessCodeShowsDutchError() async {
        let server = StubServer()
        server.reply("/api/v1/printer/check", json: #"{"fingerprint":"\#(fp)","pin_state":"match","access_code_ok":true}"#)
        let model = PrinterSettingsModel(session: makeSession(server))
        fill(model)
        server.reply("/api/v1/printer/check", StubServer.Reply(status: 422, body: #"{"error":"x","code":"invalid_request","reason":"access_code_rejected"}"#))
        await model.testConnection()
        #expect(model.message?.isError == true && model.message?.text.contains("access code") == true && !model.canSave)
    }

    @Test func untrustedDeviceCannotTest() {
        let model = PrinterSettingsModel(session: makeSession(StubServer(), trusted: false))
        fill(model)
        #expect(!model.canTest && model.loginHint != nil)
    }
}

@Suite @MainActor struct DevicesModelTests {
    private let list = """
    {"devices":[{"id":"aaaaaaaaaaaa","name":"iPad","created":"2026-11-30T10:00:00Z","last_seen":"2026-11-30T10:00:00Z","method":"password","current":false},
    {"id":"bbbbbbbbbbbb","name":"iPhone","created":"2026-11-30T10:00:00Z","last_seen":"2026-11-30T10:00:00Z","method":"password","current":true}]}
    """

    @Test func loadsAndRevokesAnotherDevice() async {
        let server = StubServer()
        server.reply("/api/v1/devices", json: list)
        server.reply("/api/v1/devices/aaaaaaaaaaaa", StubServer.Reply(status: 204))
        let model = DevicesModel(session: makeSession(server))
        await model.load()
        #expect(model.devices.count == 2)
        await model.revoke(model.devices[0])
        #expect(model.devices.map(\.id) == ["bbbbbbbbbbbb"] && model.message?.isError == false)
    }

    @Test func revokingOwnDeviceLogsOut() async {
        let server = StubServer()
        server.reply("/api/v1/devices", json: list)
        server.reply("/api/v1/auth/logout", StubServer.Reply(status: 204))
        let session = makeSession(server)
        let model = DevicesModel(session: session)
        await model.load()
        await model.revoke(model.devices[1])
        #expect(!session.isTrusted && model.devices.isEmpty)
        #expect(server.requests(to: "/api/v1/devices/bbbbbbbbbbbb").isEmpty)
    }

    @Test func confirmationTextDiffersForOwnDevice() {
        let own = BridgeDevice(id: "a", name: "iPhone", created: .now, lastSeen: .now, method: "password", current: true)
        let other = BridgeDevice(id: "b", name: "iPad", created: .now, lastSeen: .now, method: "sso", current: false)
        #expect(DevicesModel.confirmationText(for: own).contains("signed out"))
        #expect(DevicesModel.confirmationText(for: other).contains("iPad"))
    }

    @Test func untrustedDeviceDoesNotLoad() async {
        let server = StubServer()
        let model = DevicesModel(session: makeSession(server, trusted: false))
        await model.load()
        #expect(server.requests(to: "/api/v1/devices").isEmpty)
    }
}

@Suite @MainActor struct PasswordModelTests {
    private func model(_ server: StubServer) -> PasswordModel { PasswordModel(session: makeSession(server)) }

    @Test func clientSideChecks() {
        let m = model(StubServer())
        m.current = "old-password-12"; m.new = "short"; m.confirm = "short"
        #expect(m.problem != nil && !m.canSubmit)
        m.new = "new-password-123"; m.confirm = "other-password-1"
        #expect(m.problem != nil)
        m.confirm = "new-password-123"
        #expect(m.problem == nil && m.canSubmit)
        m.new = "old-password-12"; m.confirm = "old-password-12"
        #expect(m.problem != nil)
    }

    @Test func successSendsFlagAndClearsFields() async {
        let server = StubServer()
        server.reply("/api/v1/users/me/password", StubServer.Reply(status: 204))
        let m = model(server)
        m.current = "old-password-12"; m.new = "new-password-123"; m.confirm = "new-password-123"; m.revokeOthers = true
        await m.submit()
        let body = server.requests(to: "/api/v1/users/me/password").first.map(bodyObject) ?? [:]
        #expect(body["revoke_other_devices"] as? Bool == true && body["new"] as? String == "new-password-123")
        #expect(m.current.isEmpty && m.new.isEmpty && m.confirm.isEmpty && m.message?.isError == false)
    }

    @Test func wrongCurrentPasswordGetsSpecificText() async {
        let server = StubServer()
        server.reply("/api/v1/users/me/password", json: #"{"error":"x","code":"invalid_credentials"}"#, status: 401)
        let m = model(server)
        m.current = "old-password-12"; m.new = "new-password-123"; m.confirm = "new-password-123"
        await m.submit()
        #expect(m.message?.text == "The current password is incorrect." && m.message?.isError == true)
        #expect(m.new == "new-password-123")
    }

    @Test func ssoDeviceGetsExplanation() async {
        let server = StubServer()
        server.reply("/api/v1/users/me/password", StubServer.Reply(status: 403, body: #"{"error":"x","code":"invalid_action","reason":"not_local_account"}"#))
        let m = model(server)
        m.current = "old-password-12"; m.new = "new-password-123"; m.confirm = "new-password-123"
        await m.submit()
        #expect(m.message?.text.contains("SSO") == true)
    }
}
