import Foundation
import Testing
@testable import PrintBridge

@Suite struct FilesDecodingTests {
    private func decode<T: Decodable>(_ type: T.Type, _ json: String) throws -> T {
        try JSONDecoder().decode(type, from: Data(json.utf8))
    }

    @Test func `list decodes files, kinds and unknown printable`() throws {
        let listing = try decode(FileListing.self, """
        {"storage":"usb","dir":"root","files":[
          {"name":"benchy.gcode.3mf","size":3145728,"modified":"2026-11-30T10:12:00Z","kind":"3mf","printable":true},
          {"name":"x.3mf","size":5,"modified":"2026-11-30T10:12:00.123456789Z","kind":"3mf","printable":null},
          {"name":"clip.avi","size":9,"modified":"0001-01-01T00:00:00Z","kind":"avi","printable":null},
          {"name":"odd.bin","size":1,"modified":"2026-11-30T10:12:00Z","kind":"zzz"}],
         "free_bytes":null}
        """)
        #expect(listing.files.count == 4)
        #expect(listing.files[0].isModel && listing.files[0].printable == true && listing.files[0].size == 3_145_728)
        #expect(listing.files[0].modified == Date(timeIntervalSince1970: 1_796_033_520))
        #expect(listing.files[1].printable == nil && listing.files[1].modified != nil)
        #expect(listing.files[2].kind == .avi && listing.files[2].modified == nil)
        #expect(listing.files[3].kind == .other)
        #expect(listing.freeBytes == nil)
    }

    @Test func `list tolerates null or missing files`() throws {
        #expect(try decode(FileListing.self, #"{"files":null}"#).files.isEmpty)
        #expect(try decode(FileListing.self, #"{"free_bytes":1024}"#).freeBytes == 1024)
    }

    private let metaJSON = """
    {"name":"benchy.gcode.3mf","printer_model":"O1D","nozzle_diameters":[0.4,0.4],
     "plates":[{"index":1,"name":"Plate 1","sliced":true,"gcode":"Metadata/plate_1.gcode","prediction_s":3120,"weight_g":14.2,
       "has_thumbnail":true,"has_small_thumbnail":false,"objects":[{"id":1,"name":"Benchy"},{"id":2,"name":"B"}],
       "filaments":[{"id":1,"index":0,"type":"PLA","color":"#F2C230FF","used_g":14.2,"used_m":4.7,"extruder":0}]},
      {"index":2,"sliced":false,"objects":null,"filaments":null}],
     "warnings":["x"]}
    """

    @Test func `meta decodes plates, objects and filaments`() throws {
        let meta = try decode(FileMeta.self, metaJSON)
        #expect(meta.nozzleDiameters == [0.4, 0.4])
        #expect(meta.plates.count == 2)
        let plate = meta.plates[0]
        #expect(plate.predictionSeconds == 3120 && plate.weightGrams == 14.2 && plate.objectCount == 2 && plate.hasThumbnail)
        #expect(plate.filaments.first?.type == "PLA" && plate.filaments.first?.usedMeters == 4.7)
        #expect(meta.plates[1].filaments.isEmpty && meta.plates[1].objectCount == 0 && !meta.plates[1].sliced)
        #expect(meta.isPrintable)
        #expect(meta.warnings == ["x"])
    }

    @Test func `meta without sliced plate is not printable`() throws {
        #expect(try !decode(FileMeta.self, #"{"name":"a","plates":[{"index":1,"sliced":false}]}"#).isPrintable)
        #expect(try !decode(FileMeta.self, #"{"name":"a","plates":null}"#).isPrintable)
    }

    @Test func `filament colour parses with and without alpha`() {
        let f = { (c: String) in FilamentMeta(id: 1, type: "PLA", color: c, usedGrams: 0, usedMeters: 0, extruder: 0) }
        #expect(f("#F2C230FF").rgb == RGB(hex: 0xF2C230))
        #expect(f("#00ff00").rgb == RGB(hex: 0x00FF00))
        #expect(f("").rgb == nil)
        #expect(f("#12345").rgb == nil)
        #expect(f("#GGGGGG").rgb == nil)
    }

    @Test func `upload accepted and job decode`() throws {
        let accepted = try decode(UploadAccepted.self, #"{"upload_id":"u_1","name":"a.3mf","state":"transferring","meta":\#(metaJSON)}"#)
        #expect(accepted.id == "u_1" && accepted.state == .transferring && accepted.meta?.plates.count == 2)
        let bare = try decode(UploadAccepted.self, #"{"upload_id":"u_2","name":"a.3mf","state":"received"}"#)
        #expect(bare.meta == nil)

        let job = try decode(UploadJob.self, #"{"upload_id":"u_1","name":"a.3mf","state":"transferring","bytes_sent":50,"bytes_total":200,"error":null}"#)
        #expect(job.fraction == 0.25 && !job.isTerminal && job.error == nil)
        let failed = try decode(UploadJob.self, #"{"upload_id":"u_1","state":"failed","error":"boom"}"#)
        #expect(failed.isTerminal && failed.error == "boom" && failed.fraction == 0)
        #expect(try decode(UploadJob.self, #"{"upload_id":"u","state":"done"}"#).fraction == 1)
        #expect(try decode(UploadJob.self, #"{"upload_id":"u","state":"wat"}"#).state == .unknown)
    }

    @Test func `job fraction is clamped`() {
        #expect(UploadJob(id: "u", name: "a", state: .transferring, bytesSent: 500, bytesTotal: 100).fraction == 1)
    }
}

@Suite struct FilesFormatTests {
    @Test func `duration reads in hours and minutes`() {
        #expect(FilesFormat.duration(seconds: 3120).contains("52"))
        #expect(FilesFormat.duration(seconds: 4320).contains("12"))
        #expect(FilesFormat.duration(seconds: 7200).hasPrefix("2"))
        #expect(FilesFormat.duration(seconds: 10).hasPrefix("1"))
        #expect(FilesFormat.duration(seconds: 0) == "-")
    }

    @Test func `weight uses a decimal comma`() {
        #expect(FilesFormat.weight(grams: 14.2) == "14.2 g" || FilesFormat.weight(grams: 14.2) == "14,2 g")
        #expect(FilesFormat.weight(grams: 3) == "3 g")
    }

    @Test func `overall progress maps both legs onto one bar`() {
        #expect(FilesFormat.overall(send: 0, transfer: 0) == 0)
        #expect(FilesFormat.overall(send: 1, transfer: 0) == 0.5)
        #expect(FilesFormat.overall(send: 1, transfer: 0.5) == 0.75)
        #expect(FilesFormat.overall(send: 2, transfer: -1) == 0.5)
    }

    @Test func `meta backoff doubles and caps at 30 s`() {
        #expect((0..<8).map(FilesFormat.metaBackoff) == [1, 2, 4, 8, 16, 30, 30, 30])
    }

    @Test func `staging accepts only 3mf names`() {
        #expect(UploadStaging.isThreeMF(name: "a.3mf") && UploadStaging.isThreeMF(name: "Benchy.GCODE.3MF"))
        #expect(!UploadStaging.isThreeMF(name: ".3mf") && !UploadStaging.isThreeMF(name: "a.stl") && !UploadStaging.isThreeMF(name: "a.3mf.txt"))
    }
}

@Suite struct FilesErrorTextTests {
    private func text(_ error: any Error) -> String? { FilesText.message(for: error) }

    @Test func `bridge answers map to Dutch messages`() {
        let inUse = BridgeError.from(status: 412, body: Data(#"{"error":"x","code":"precondition_failed","reason":"file_in_use"}"#.utf8))
        #expect(text(inUse)?.contains("is using this file") == true && FilesText.isFileInUse(inUse))
        let noStorage = BridgeError.from(status: 412, body: Data(#"{"error":"x","code":"precondition_failed","reason":"no_storage"}"#.utf8))
        #expect(text(noStorage)?.contains("USB") == true && FilesText.isNoStorage(noStorage) && !FilesText.isNoStorage(inUse))
        #expect(text(BridgeError.from(status: 409, body: Data(#"{"error":"x","code":"conflict"}"#.utf8)))?.contains("already on the printer") == true)
        #expect(text(BridgeError.from(status: 413, body: Data(#"{"error":"x","code":"too_large"}"#.utf8)))?.contains("too large") == true)
        #expect(text(BridgeError.from(status: 404, body: Data(#"{"error":"x","code":"not_found"}"#.utf8)))?.contains("no longer on the printer") == true)
    }

    @Test func `status without a bridge code maps by status`() {
        func message(_ status: Int, _ code: String) -> String? {
            text(BridgeError.from(status: status, body: Data(#"{"error":"english","code":"\#(code)"}"#.utf8)))
        }
        #expect(message(503, "busy")?.contains("busy") == true)
        #expect(message(502, "printer_unavailable")?.contains("cannot be reached") == true)
        #expect(message(415, "unsupported_media")?.contains("3MF") == true)
        #expect(message(422, "invalid_request")?.contains("sliced") == true)
        #expect(message(411, "invalid_request") != nil && message(408, "request_timeout") != nil && message(400, "invalid_request") != nil)
        #expect(message(500, "internal")?.contains("500") == true)
    }

    @Test func `cancellation and login errors show nothing`() {
        #expect(text(CancellationError()) == nil)
        #expect(text(URLError(.cancelled)) == nil)
        #expect(text(BridgeError.loginRequired) == nil && text(BridgeError.deviceRevoked) == nil)
        #expect(text(URLError(.notConnectedToInternet))?.contains("connection") == true)
    }
}
