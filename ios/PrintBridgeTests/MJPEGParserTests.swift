import Foundation
import Testing
@testable import PrintBridge

@Suite struct MJPEGParserTests {
    private func part(_ body: [UInt8], boundary: String = "--frame") -> Data {
        Data("\(boundary)\r\nContent-Type: image/jpeg\r\nContent-Length: \(body.count)\r\n\r\n".utf8)
            + Data(body) + Data("\r\n".utf8)
    }

    private func frames(from data: Data) throws -> [Data] {
        var parser = MJPEGParser()
        return try data.compactMap { try parser.append($0) }
    }

    @Test func splitsConsecutiveFrames() throws {
        let one: [UInt8] = [0xFF, 0xD8, 0x0D, 0x0A, 0x2D, 0x2D, 0xFF, 0xD9] // body may contain CRLF and dashes
        let two: [UInt8] = [0xFF, 0xD8, 0x01, 0xFF, 0xD9]
        let got = try frames(from: part(one) + part(two))
        #expect(got == [Data(one), Data(two)])
    }

    @Test func deliversAFrameAsSoonAsItsLastByteArrives() throws {
        var parser = MJPEGParser()
        let data = part([1, 2, 3])
        var delivered: [Data] = []
        for byte in data.dropLast(2) { if let f = try parser.append(byte) { delivered.append(f) } }
        #expect(delivered == [Data([1, 2, 3])]) // before the trailing CRLF
    }

    @Test func headerNamesAreCaseInsensitive() throws {
        let data = Data("--frame\r\ncontent-length: 2\r\n\r\n".utf8) + Data([7, 8])
        #expect(try frames(from: data) == [Data([7, 8])])
    }

    @Test func rejectsBadLengthsAndRunawayHeaders() {
        #expect(throws: MJPEGParser.ParseError.badLength) {
            _ = try frames(from: Data("--frame\r\nContent-Length: 99999999\r\n\r\n".utf8))
        }
        #expect(throws: MJPEGParser.ParseError.badLength) {
            _ = try frames(from: Data("--frame\r\nContent-Length: abc\r\n\r\n".utf8))
        }
        #expect(throws: MJPEGParser.ParseError.headerTooLong) {
            _ = try frames(from: Data(repeating: UInt8(ascii: "x"), count: 2000))
        }
    }
}
