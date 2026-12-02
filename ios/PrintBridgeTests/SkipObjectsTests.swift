import Foundation
import Testing
@testable import PrintBridge

@Suite @MainActor struct SkipObjectsModelTests {
    private func loaded(_ gateway: FakeExtrasGateway = FakeExtrasGateway()) async -> (SkipObjectsModel, FakeExtrasGateway) {
        gateway.api.objectsResult = .success(JobObjects(job: "Parts", plate: 1, objects: [
            JobObject(id: 21, name: "Gear", skipped: false), JobObject(id: 22, name: "Lid", skipped: false),
            JobObject(id: 23, name: "Peg", skipped: true)]))
        let model = SkipObjectsModel(gateway: gateway)
        await model.load()
        return (model, gateway)
    }

    @Test func `load lists objects`() async {
        let (model, _) = await loaded()
        #expect(model.phase == .loaded && model.objects.count == 3)
    }

    @Test func `load failure shows a message`() async {
        let gateway = FakeExtrasGateway()
        gateway.api.objectsResult = .failure(BridgeError.preconditionFailed(code: "printer_not_printing", message: "x"))
        let model = SkipObjectsModel(gateway: gateway)
        await model.load()
        #expect(model.phase == .failed("The printer is not printing."))
    }

    @Test func `skipped objects cannot be selected and confirm needs a selection`() async {
        let (model, _) = await loaded()
        #expect(!model.canConfirm)
        model.toggle(23)
        #expect(model.selected.isEmpty)
        model.toggle(21)
        #expect(model.canConfirm)
        model.toggle(21)
        #expect(!model.canConfirm)
    }

    @Test func `skipping every remaining object is refused`() async {
        let (model, gateway) = await loaded()
        model.toggle(21); model.toggle(22)
        #expect(model.wouldSkipAll && !model.canConfirm)
        #expect(await model.skip() == false)
        #expect(!gateway.api.calls.contains { $0.hasPrefix("skip:") })
    }

    @Test func `skip sends the selected ids`() async {
        let (model, gateway) = await loaded()
        model.toggle(22)
        #expect(await model.skip())
        #expect(gateway.api.calls.last == "skip:22" && model.phase == .done)
    }

    @Test func `not logged in asks for login and sends nothing`() async {
        let gateway = FakeExtrasGateway()
        gateway.canControl = false
        let (model, _) = await loaded(gateway)
        model.toggle(21)
        #expect(await model.skip() == false)
        #expect(gateway.loginRequests == 1 && !gateway.api.calls.contains { $0.hasPrefix("skip:") })
    }

    @Test func `printer refusal is shown and keeps the sheet open`() async {
        let (model, gateway) = await loaded()
        gateway.api.skipResult = .failure(BridgeError.preconditionFailed(code: "printer_not_printing", message: "x"))
        model.toggle(21)
        #expect(await model.skip() == false)
        #expect(model.message == "The printer is not printing." && model.phase == .loaded)
    }
}

@Suite struct SkipObjectsClientTests {
    private func setup() -> (StubServer, BridgeClient) {
        let server = StubServer()
        var config = server.config
        config.deviceToken = "dev-token"
        return (server, server.client(config))
    }

    private static func bodyData(of request: URLRequest) -> Data? {
        if let body = request.httpBody { return body }
        guard let stream = request.httpBodyStream else { return nil }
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

    @Test func `objects decode`() async throws {
        let (server, client) = setup()
        server.reply("/api/v1/print/objects", json: #"{"job":"Parts","plate":2,"objects":[{"id":21,"name":"Gear","skipped":false}]}"#)
        let result = try await client.jobObjects()
        #expect(result.plate == 2 && result.objects == [JobObject(id: 21, name: "Gear", skipped: false)])
    }

    @Test func `skip body and device token`() async throws {
        let (server, client) = setup()
        server.reply("/api/v1/print/objects/skip", StubServer.Reply(status: 202, body: #"{"status":"sent"}"#))
        try await client.skipObjects(ids: [21, 22])
        let request = try #require(server.requests(to: "/api/v1/print/objects/skip").first)
        #expect(request.httpMethod == "POST" && request.value(forHTTPHeaderField: "X-Device-Token") == "dev-token")
        let raw = try #require(Self.bodyData(of: request))
        let decoded = try JSONDecoder().decode(SkipObjectsRequest.self, from: raw)
        #expect(decoded.ids == [21, 22])
    }
}

@Suite struct FirmwareInfoTests {
    @Test func `info carries the firmware`() throws {
        let info = try JSONDecoder().decode(BridgeInfo.self, from: Data(#"{"login_methods":[],"device_trusted":false,"firmware":"01.02.03.04"}"#.utf8))
        #expect(info.firmware == "01.02.03.04")
        let old = try JSONDecoder().decode(BridgeInfo.self, from: Data(#"{"login_methods":[],"device_trusted":false}"#.utf8))
        #expect(old.firmware == nil)
    }

    @Test func `version text`() {
        #expect(FirmwareText.version("01.02", loaded: true) == "01.02")
        #expect(FirmwareText.version("", loaded: false) == "Loading...")
    }
}
