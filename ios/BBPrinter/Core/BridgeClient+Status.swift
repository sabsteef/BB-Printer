import Foundation

nonisolated struct BridgeInfo: Decodable, Sendable {
    let loginMethods: [String]
    let deviceTrusted: Bool
    /// Whether the bridge has print start switched on; nil on a bridge too old to say.
    let printStart: Bool?
    /// Whether the bridge has calibration switched on; nil on a bridge too old to say.
    let calibration: Bool?
    /// Whether the bridge has the NAS slicer switched on; nil on a bridge too old to say.
    let slicer: Bool?
    /// Printer firmware version from get_version; nil until the printer has answered or on an old bridge.
    let firmware: String?
    enum CodingKeys: String, CodingKey {
        case loginMethods = "login_methods"
        case deviceTrusted = "device_trusted"
        case printStart = "print_start"
        case calibration, slicer, firmware
    }

    init(loginMethods: [String], deviceTrusted: Bool, printStart: Bool? = nil, calibration: Bool? = nil, slicer: Bool? = nil, firmware: String? = nil) {
        self.loginMethods = loginMethods
        self.deviceTrusted = deviceTrusted
        self.printStart = printStart
        self.calibration = calibration
        self.slicer = slicer
        self.firmware = firmware
    }

    /// A Go nil slice arrives as `null`, so a missing or null list means no methods.
    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        loginMethods = try c.decodeIfPresent([String].self, forKey: .loginMethods) ?? []
        deviceTrusted = try c.decode(Bool.self, forKey: .deviceTrusted)
        printStart = try c.decodeIfPresent(Bool.self, forKey: .printStart)
        calibration = try c.decodeIfPresent(Bool.self, forKey: .calibration)
        slicer = try c.decodeIfPresent(Bool.self, forKey: .slicer)
        firmware = try c.decodeIfPresent(String.self, forKey: .firmware)
    }

    var supportsSSO: Bool { loginMethods.contains("sso") }
}

nonisolated extension BridgeClient {
    func info() async throws -> BridgeInfo {
        try await decode(BridgeInfo.self, from: makeRequest("api/v1/info", sendDeviceToken: true))
    }

    func state() async throws -> Snapshot {
        try await decode(Snapshot.self, from: makeRequest("api/v1/state"))
    }

    /// Live state updates. Ends when the connection drops; the caller decides whether to retry.
    func events() -> AsyncThrowingStream<Snapshot, any Error> {
        let request = makeRequest("api/v1/events")
        let session = session
        return AsyncThrowingStream { continuation in
            let task = Task {
                do {
                    var streaming = request
                    streaming.timeoutInterval = 120 // the bridge pings every 25 s
                    let (bytes, response) = try await session.bytes(for: streaming)
                    try Self.check(response, body: Data())
                    let parser = SSEParser(), decoder = JSONDecoder()
                    for try await line in bytes.lines {
                        guard let payload = parser.payload(fromLine: line) else { continue }
                        continuation.yield(try decoder.decode(Snapshot.self, from: Data(payload.utf8)))
                    }
                    continuation.finish()
                } catch {
                    continuation.finish(throwing: error)
                }
            }
            continuation.onTermination = { _ in task.cancel() }
        }
    }
}
