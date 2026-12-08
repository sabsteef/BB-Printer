import Foundation
import Testing
@testable import BBPrinter

@Suite struct BuildPlateTests {
    private func status(_ json: String) throws -> PrinterStatus {
        PrinterStatus(state: try JSONDecoder().decode(JSONValue.self, from: Data(json.utf8)))
    }

    @Test func `a known plate code gets its name`() throws {
        let status = try status(#"{"print":{"device":{"plate":{"base":9,"cur_id":"P0301","mat":1,"tar_id":""}}}}"#)
        #expect(status.plate == .known("Cool Plate SuperTack"))
    }

    @Test func `an unknown code is shown with the code`() throws {
        let plate = try #require(BuildPlate(code: "P0999"))
        #expect(plate == .unknown(code: "P0999"))
        #expect(plate.title.contains("P0999"))
    }

    @Test func `no plate when the printer reports none`() throws {
        #expect(try status(#"{"print":{"device":{"plate":{"cur_id":""}}}}"#).plate == nil)
        #expect(try status(#"{"print":{}}"#).plate == nil)
    }
}
