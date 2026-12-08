import Foundation

nonisolated extension BridgeClient {
    func snapshotJPEG() async throws -> Data {
        try await data(for: makeRequest("api/v1/camera/frame.jpeg"))
    }

    /// Live view: JPEG frames from the bridge's multipart MJPEG stream (about 5 per second).
    /// The stream ends with an error when the connection drops; the caller decides when to reconnect.
    func liveFrames() -> AsyncThrowingStream<Data, any Error> {
        let request = makeRequest("api/v1/camera/stream.mjpeg")
        let session = session
        return AsyncThrowingStream { continuation in
            let task = Task {
                do {
                    let (bytes, response) = try await session.bytes(for: request)
                    try Self.check(response, body: Data())
                    var parser = MJPEGParser()
                    for try await byte in bytes {
                        if let frame = try parser.append(byte) { continuation.yield(frame) }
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

/// Splits a `multipart/x-mixed-replace` body (go2rtc: `--frame`, `Content-Type`, `Content-Length`, JPEG)
/// into frames. Fed byte by byte so a frame is delivered the moment its last byte arrives.
nonisolated struct MJPEGParser {
    enum ParseError: Error, Equatable { case headerTooLong, badLength }

    static let maxHeaderBytes = 1024
    static let maxFrameBytes = 4 << 20

    private var buffer = Data()
    private var frameLength: Int?
    private var pendingLength: Int?

    mutating func append(_ byte: UInt8) throws -> Data? {
        buffer.append(byte)
        if let length = frameLength {
            guard buffer.count == length else { return nil }
            defer { buffer.removeAll(keepingCapacity: true); frameLength = nil }
            return buffer
        }
        guard byte == UInt8(ascii: "\n") else {
            if buffer.count > Self.maxHeaderBytes { throw ParseError.headerTooLong }
            return nil
        }
        // A blank line ends the part headers; the lines before it carry Content-Length.
        let line = String(decoding: buffer, as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines)
        buffer.removeAll(keepingCapacity: true)
        if let value = Self.headerValue(line, name: "content-length") {
            guard let length = Int(value), (1...Self.maxFrameBytes).contains(length) else { throw ParseError.badLength }
            pendingLength = length
        } else if line.isEmpty, let length = pendingLength {
            frameLength = length
            pendingLength = nil
        }
        return nil
    }

    private static func headerValue(_ line: String, name: String) -> String? {
        guard let colon = line.firstIndex(of: ":"), line[..<colon].lowercased() == name else { return nil }
        return line[line.index(after: colon)...].trimmingCharacters(in: .whitespaces)
    }
}
