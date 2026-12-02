import Foundation
import Testing
@testable import PrintBridge

@Suite struct BridgeActionEncodingTests {
    private func json(_ data: Data) throws -> String {
        let object = try JSONSerialization.jsonObject(with: data)
        let sorted = try JSONSerialization.data(withJSONObject: object, options: [.sortedKeys])
        return String(decoding: sorted, as: UTF8.self)
    }

    @Test(arguments: [
        (PrinterCommand.refresh, #"{"action":"refresh","params":{}}"#),
        (.pause, #"{"action":"pause","params":{}}"#),
        (.resume, #"{"action":"resume","params":{}}"#),
        (.stop, #"{"action":"stop","params":{}}"#),
        (.speed(.silent), #"{"action":"speed","params":{"level":1}}"#),
        (.speed(.ludicrous), #"{"action":"speed","params":{"level":4}}"#),
        (.chamberLight(on: true), #"{"action":"light","params":{"node":"chamber_light","on":true}}"#),
        (.chamberLight(on: false), #"{"action":"light","params":{"node":"chamber_light","on":false}}"#),
    ])
    func `core commands encode as action plus params`(command: PrinterCommand, golden: String) throws {
        #expect(try json(command.body()) == golden)
    }

    @Test func `custom actions use their static name`() throws {
        struct Probe: BridgeAction {
            static let action = "probe_test"
            let slotId: Int
            enum CodingKeys: String, CodingKey { case slotId = "slot_id" }
        }
        #expect(try json(Probe(slotId: 2).body()) == #"{"action":"probe_test","params":{"slot_id":2}}"#)
    }

    @Test func `commands are posted to the commands endpoint as JSON`() throws {
        let config = BridgeConfig(baseURL: URL(string: "https://h2d.example.com")!,
                                  accessClientID: "", accessClientSecret: "", token: String(repeating: "t", count: 64))
        let request = try BridgeClient(config: config).jsonRequest(CoreAction.Speed(level: 3).envelope, to: "api/v1/commands")
        #expect(request.httpMethod == "POST")
        #expect(request.url?.path() == "/api/v1/commands")
        #expect(request.value(forHTTPHeaderField: "Content-Type") == "application/json")
        #expect(try json(#require(request.httpBody)) == #"{"action":"speed","params":{"level":3}}"#)
    }
}
