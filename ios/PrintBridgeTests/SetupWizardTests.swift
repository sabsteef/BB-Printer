import Foundation
import Testing
@testable import PrintBridge

private nonisolated let untrustedInfo = #"{"login_methods":["password"],"device_trusted":false}"#
private nonisolated let refused = #"{"error":"unauthorized","code":"unauthorized"}"#

@MainActor private final class Rig {
    let server = StubServer()
    var saved: [BridgeConfig] = []
    var forgotten = 0
    private(set) var model: SetupModel!

    /// `found` builds the pairing left in the Keychain, usually from this rig's own server.
    init(found: ((StubServer) -> BridgeConfig)? = nil) {
        let server = server
        server.reply("/api/v1/info", json: untrustedInfo)
        model = SetupModel(found: found?(server), makeClient: { server.client($0) },
                           save: { [unowned self] in saved.append($0) }, forget: { [unowned self] in forgotten += 1 })
    }

    var code: String { server.config.pairingCode() }
}

@Suite @MainActor struct SetupWizardTests {
    @Test func `a new user goes from welcome through pairing to the login step`() async {
        let rig = Rig()
        #expect(rig.model.step == .welcome && rig.model.position == nil)
        rig.model.start()
        #expect(rig.model.step == .pair && rig.model.position == 1)
        rig.model.code = rig.code
        await rig.model.pair()
        #expect(rig.model.step == .login && rig.model.error == nil)
        #expect(rig.saved == [rig.server.config] && rig.model.code.isEmpty)
        #expect(rig.model.session?.config == rig.server.config)
    }

    @Test func `a code the bridge refuses is not stored`() async {
        let rig = Rig()
        rig.server.reply("/api/v1/info", json: refused, status: 401)
        rig.model.start()
        rig.model.code = rig.code
        await rig.model.pair()
        #expect(rig.model.step == .pair && rig.saved.isEmpty && rig.model.session == nil)
        #expect(rig.model.error == SetupError.tokenRefused.errorDescription)
    }

    @Test func `text that is no pairing code is explained`() async {
        let rig = Rig()
        rig.model.start()
        rig.model.code = "hello"
        await rig.model.pair()
        #expect(rig.model.error == SetupError.badCode.errorDescription && rig.saved.isEmpty)
        #expect(rig.server.requests(to: "/api/v1/info").isEmpty)
    }

    @Test func `a pairing left in the Keychain is only used after the bridge accepts it`() async {
        let rig = Rig(found: \.config)
        #expect(rig.model.found == rig.server.config && rig.model.step == .welcome)

        let stale = Rig(found: \.config)
        stale.server.reply("/api/v1/info", json: refused, status: 401)
        await stale.model.useFound()
        #expect(stale.model.step == .pair && stale.model.found == nil && stale.forgotten == 1 && stale.model.session == nil)
        #expect(stale.model.error == SetupError.staleFound.errorDescription)

        let good = Rig(found: \.config)
        await good.model.useFound()
        #expect(good.model.step == .login && good.forgotten == 0 && good.model.session != nil)
    }

    @Test func `a found pairing can be dropped for a new code`() {
        let rig = Rig(found: \.config)
        rig.model.discardFound()
        #expect(rig.model.found == nil && rig.forgotten == 1 && rig.model.step == .pair)
    }

    @Test func `a trusted pairing skips the login and checks the printer`() async throws {
        let rig = Rig(found: { server in
            var config = server.config
            config.deviceToken = "device-token"
            return config
        })
        rig.server.reply("/api/v1/info", json: #"{"login_methods":["password"],"device_trusted":true}"#)
        rig.server.reply("/api/v1/printer", json: #"{"configured":true,"host":"192.168.1.50","serial":"ABCD1234","access_code_set":true}"#)
        rig.server.reply("/api/v1/state", json: #"{"connected":true,"state":{}}"#)
        await rig.model.useFound()
        #expect(rig.model.step == .printer)
        await rig.model.checkPrinter()
        #expect(rig.model.printer == .init(configured: true, host: "192.168.1.50", connected: true))
    }

    @Test func `a bridge without a printer says so`() async {
        let rig = Rig()
        rig.server.reply("/api/v1/printer", json: #"{"configured":false,"access_code_set":false}"#)
        rig.model.start()
        rig.model.code = rig.code
        await rig.model.pair()
        rig.model.next() // skip the login
        #expect(rig.model.step == .printer)
        await rig.model.checkPrinter()
        #expect(rig.model.printer == .init(configured: false, host: nil, connected: false))
        #expect(rig.server.requests(to: "/api/v1/state").isEmpty)
    }

    @Test func `the steps run in order`() async {
        let rig = Rig()
        rig.model.start()
        rig.model.code = rig.code
        await rig.model.pair()
        #expect(rig.model.step == .login)
        rig.model.next()
        rig.model.next()
        #expect(rig.model.step == .extras && rig.model.position == 4)
        rig.model.next()
        #expect(rig.model.step == .done && rig.model.position == nil)
        rig.model.back()
        #expect(rig.model.step == .extras)
    }
}

@Suite @MainActor struct SetupWizardReviewTests {
    @Test func `a device login the bridge revoked asks to sign in again`() async {
        let rig = Rig(found: { server in
            var config = server.config
            config.deviceToken = "old-device-token"
            return config
        })
        await rig.model.useFound() // the bridge answers device_trusted false
        #expect(rig.model.step == .login && rig.model.session?.isTrusted == false)
        #expect(rig.model.session?.isPresentingLogin == true)
    }

    @Test func `from the login step one can pair with another bridge`() async {
        let rig = Rig()
        rig.model.start()
        rig.model.code = rig.code
        await rig.model.pair()
        rig.model.back()
        #expect(rig.model.step == .pair && rig.model.session == nil && rig.forgotten == 1)
    }

    @Test func `an unreachable bridge does not lock out a found pairing`() async {
        let rig = Rig(found: \.config)
        rig.server.reply("/api/v1/info", StubServer.Reply(failure: URLError(.notConnectedToInternet)))
        await rig.model.useFound()
        #expect(rig.model.step == .welcome && rig.model.foundUnchecked && rig.model.error != nil && rig.forgotten == 0)
        rig.model.useFoundUnchecked()
        #expect(rig.model.step == .done && rig.model.session?.config == rig.server.config)
    }

    @Test func `the login step is left only once`() async {
        let rig = Rig()
        rig.model.start()
        rig.model.code = rig.code
        await rig.model.pair()
        rig.model.loginFinished()
        rig.model.next() // extras
        rig.model.loginFinished() // a late dismissal must not jump back
        #expect(rig.model.step == .extras)
    }

    @Test func `a status the bridge refuses is shown, not reported as an unreachable printer`() async {
        let rig = Rig(found: { server in
            var config = server.config
            config.deviceToken = "device-token"
            return config
        })
        rig.server.reply("/api/v1/info", json: #"{"login_methods":["password"],"device_trusted":true}"#)
        rig.server.reply("/api/v1/printer", json: #"{"configured":true,"host":"192.168.1.50","access_code_set":true}"#)
        rig.server.reply("/api/v1/state", StubServer.Reply(failure: URLError(.timedOut)))
        await rig.model.useFound()
        await rig.model.checkPrinter()
        #expect(rig.model.printer == nil && rig.model.error != nil)
    }
}
