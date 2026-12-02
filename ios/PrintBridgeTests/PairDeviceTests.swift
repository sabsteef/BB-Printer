import Foundation
import Testing
@testable import PrintBridge

private nonisolated let trustedInfo = #"{"login_methods":["password"],"device_trusted":true}"#
private nonisolated let untrustedInfo = #"{"login_methods":["password"],"device_trusted":false}"#

@MainActor private final class Rig {
    let server = StubServer()
    var copied: [String] = []
    var asked = 0
    var infoAfterPrompt: String?
    var verdict: Result<Void, any Error> = .success(())
    let session: BridgeSession
    private(set) var model: PairDeviceModel!

    init(trusted: Bool = true, info: String = trustedInfo) {
        var config = server.config
        config.deviceToken = trusted ? "device-token" : nil
        config.accessClientID = "id.access"
        config.accessClientSecret = "s3cret"
        let server = server
        session = BridgeSession(config: config, persist: { _ in }, makeClient: { server.client($0) })
        server.reply("/api/v1/info", json: info)
        model = PairDeviceModel(session: session, authenticate: { [unowned self] in
            asked += 1
            if let infoAfterPrompt { server.reply("/api/v1/info", json: infoAfterPrompt) }
            try verdict.get()
        }, copy: { [unowned self] in copied.append($0) })
    }
}

@Suite @MainActor struct PairDeviceTests {
    @Test func `the code pairs a new device but never carries this device's login`() async throws {
        let rig = Rig()
        await rig.model.copyCode()
        let code = try #require(rig.copied.first)
        #expect(rig.asked == 1 && rig.copied.count == 1 && rig.model.message?.isError == false)

        let parsed = try BridgeConfig.fromPairingCode(code)
        var expected = rig.session.config
        expected.deviceToken = nil
        #expect(parsed == expected)
        let decoded = try #require(Data(base64Encoded: code))
        let text = try #require(String(data: decoded, encoding: .utf8))
        #expect(!text.contains("device-token"))
    }

    @Test func `a bridge without Cloudflare gives a code without its keys`() throws {
        let config = BridgeConfig(baseURL: URL(string: "http://192.168.1.20:8080")!, accessClientID: "", accessClientSecret: "",
                                  token: String(repeating: "b", count: 64), deviceToken: "device-token")
        let decoded = try #require(Data(base64Encoded: config.pairingCode()))
        #expect(try #require(String(data: decoded, encoding: .utf8)).contains("cf_") == false)
        #expect(try BridgeConfig.fromPairingCode(config.pairingCode()).accessClientID.isEmpty)
    }

    @Test func `without a login nothing is copied and nothing is asked`() async {
        let rig = Rig(trusted: false)
        await rig.model.copyCode()
        #expect(rig.copied.isEmpty && rig.asked == 0)
    }

    @Test func `a device revoked on the bridge gets no code`() async {
        let rig = Rig(info: untrustedInfo)
        await rig.model.copyCode()
        #expect(rig.copied.isEmpty && rig.asked == 0 && !rig.session.isTrusted)
    }

    @Test func `a device revoked while the prompt is open gets no code`() async {
        let rig = Rig()
        rig.infoAfterPrompt = untrustedInfo
        await rig.model.copyCode()
        #expect(rig.asked == 1 && rig.copied.isEmpty && !rig.session.isTrusted)
    }

    @Test func `an unreachable bridge gives no code`() async {
        let rig = Rig()
        rig.server.reply("/api/v1/info", StubServer.Reply(failure: URLError(.notConnectedToInternet)))
        await rig.model.copyCode()
        #expect(rig.copied.isEmpty && rig.asked == 0 && rig.model.message?.isError == true)
    }

    @Test func `cancelling the device check copies nothing and shows no error`() async {
        let rig = Rig()
        rig.verdict = .failure(DeviceOwnerCheck.Failure.cancelled)
        await rig.model.copyCode()
        #expect(rig.asked == 1 && rig.copied.isEmpty && rig.model.message == nil)
    }

    @Test func `a device without a passcode gets no code`() async {
        let rig = Rig()
        rig.verdict = .failure(DeviceOwnerCheck.Failure.unavailable)
        await rig.model.copyCode()
        #expect(rig.copied.isEmpty && rig.model.message?.isError == true)
    }
}
