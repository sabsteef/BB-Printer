import Foundation

/// Where a file lives on the printer. The bridge maps these names to FTPS paths; the app never sends paths.
nonisolated enum FileStorage: String, Sendable, CaseIterable {
    case usb
    case `internal`
    /// The printer's internal storage, reached through the bridge's port 6000 tunnel when no SD/USB is inserted.
    case emmc

    /// Files can be deleted from SD/USB; the printer offers no delete for its internal storage in LAN mode.
    var canDelete: Bool { self != .emmc }
}

nonisolated enum FileDirectory: String, Sendable, CaseIterable {
    case root, cache, timelapse, model
}

nonisolated enum FileKind: String, Sendable, Equatable {
    case threeMF = "3mf"
    case gcode, avi, mp4, other

    init(wire: String) { self = FileKind(rawValue: wire) ?? .other }
}

/// Parses the bridge's RFC 3339 timestamps (with or without fractional seconds). Go's zero time means "unknown".
nonisolated enum WireDate {
    static func parse(_ text: String) -> Date? {
        let plain = ISO8601DateFormatter()
        let fractional = ISO8601DateFormatter()
        fractional.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        guard let date = plain.date(from: text) ?? fractional.date(from: text) else { return nil }
        return date.timeIntervalSince1970 > 0 ? date : nil
    }
}

nonisolated struct PrinterFile: Decodable, Sendable, Equatable, Identifiable {
    let name: String
    let size: Int64
    let modified: Date?
    let kind: FileKind
    /// `nil` until the bridge has parsed the 3MF.
    let printable: Bool?
    /// Where the file lives; not on the wire per file, set from the listing or the upload that made it.
    var storage: FileStorage = .usb

    var id: String { name }
    var isModel: Bool { kind == .threeMF }

    enum CodingKeys: String, CodingKey { case name, size, modified, kind, printable }

    init(name: String, size: Int64, modified: Date?, kind: FileKind, printable: Bool?, storage: FileStorage) {
        self.name = name
        self.size = size
        self.modified = modified
        self.kind = kind
        self.printable = printable
        self.storage = storage
    }

    /// The same file, placed in another storage.
    func stored(in storage: FileStorage) -> PrinterFile {
        PrinterFile(name: name, size: size, modified: modified, kind: kind, printable: printable, storage: storage)
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        name = try c.decode(String.self, forKey: .name)
        size = try c.decodeIfPresent(Int64.self, forKey: .size) ?? 0
        modified = try c.decodeIfPresent(String.self, forKey: .modified).flatMap(WireDate.parse)
        kind = FileKind(wire: try c.decodeIfPresent(String.self, forKey: .kind) ?? "other")
        printable = try c.decodeIfPresent(Bool.self, forKey: .printable)
    }
}

nonisolated struct FileListing: Decodable, Sendable, Equatable {
    let files: [PrinterFile]
    let freeBytes: Int64?

    enum CodingKeys: String, CodingKey {
        case files
        case freeBytes = "free_bytes"
    }

    init(files: [PrinterFile], freeBytes: Int64? = nil) {
        self.files = files
        self.freeBytes = freeBytes
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        files = try c.decodeIfPresent([PrinterFile].self, forKey: .files) ?? []
        freeBytes = try c.decodeIfPresent(Int64.self, forKey: .freeBytes)
    }
}

nonisolated struct FilamentMeta: Decodable, Sendable, Equatable, Identifiable {
    let id: Int
    let type: String
    /// `#RRGGBBAA` (or `#RRGGBB`).
    let color: String
    let usedGrams: Double
    let usedMeters: Double
    let extruder: Int

    enum CodingKeys: String, CodingKey {
        case id, type, color, extruder
        case usedGrams = "used_g"
        case usedMeters = "used_m"
    }

    init(id: Int, type: String, color: String, usedGrams: Double, usedMeters: Double, extruder: Int) {
        self.id = id
        self.type = type
        self.color = color
        self.usedGrams = usedGrams
        self.usedMeters = usedMeters
        self.extruder = extruder
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decodeIfPresent(Int.self, forKey: .id) ?? 0
        type = try c.decodeIfPresent(String.self, forKey: .type) ?? ""
        color = try c.decodeIfPresent(String.self, forKey: .color) ?? ""
        usedGrams = try c.decodeIfPresent(Double.self, forKey: .usedGrams) ?? 0
        usedMeters = try c.decodeIfPresent(Double.self, forKey: .usedMeters) ?? 0
        extruder = try c.decodeIfPresent(Int.self, forKey: .extruder) ?? -1 // missing = unknown nozzle, never silently "right"
    }

    /// The colour as RGB; alpha is ignored. `nil` when the text is not hex.
    var rgb: RGB? {
        let digits = color.hasPrefix("#") ? String(color.dropFirst()) : color
        guard digits.count == 6 || digits.count == 8, let value = UInt32(digits.prefix(6), radix: 16) else { return nil }
        return RGB(hex: value)
    }
}

nonisolated struct PlateMeta: Decodable, Sendable, Equatable, Identifiable {
    let index: Int
    let name: String
    let sliced: Bool
    let predictionSeconds: Int
    let weightGrams: Double
    let hasThumbnail: Bool
    let objectCount: Int
    let filaments: [FilamentMeta]

    var id: Int { index }

    enum CodingKeys: String, CodingKey {
        case index, name, sliced, objects, filaments
        case predictionSeconds = "prediction_s"
        case weightGrams = "weight_g"
        case hasThumbnail = "has_thumbnail"
    }

    init(index: Int, name: String = "", sliced: Bool = true, predictionSeconds: Int = 0, weightGrams: Double = 0,
         hasThumbnail: Bool = true, objectCount: Int = 0, filaments: [FilamentMeta] = []) {
        self.index = index
        self.name = name
        self.sliced = sliced
        self.predictionSeconds = predictionSeconds
        self.weightGrams = weightGrams
        self.hasThumbnail = hasThumbnail
        self.objectCount = objectCount
        self.filaments = filaments
    }

    private struct Placeholder: Decodable {}

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        index = try c.decode(Int.self, forKey: .index)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        sliced = try c.decodeIfPresent(Bool.self, forKey: .sliced) ?? false
        predictionSeconds = try c.decodeIfPresent(Int.self, forKey: .predictionSeconds) ?? 0
        weightGrams = try c.decodeIfPresent(Double.self, forKey: .weightGrams) ?? 0
        hasThumbnail = try c.decodeIfPresent(Bool.self, forKey: .hasThumbnail) ?? false
        objectCount = try c.decodeIfPresent([Placeholder].self, forKey: .objects)?.count ?? 0
        filaments = try c.decodeIfPresent([FilamentMeta].self, forKey: .filaments) ?? []
    }
}

nonisolated struct FileMeta: Decodable, Sendable, Equatable {
    let name: String
    let printerModel: String
    let nozzleDiameters: [Double]
    let plates: [PlateMeta]
    let warnings: [String]

    enum CodingKeys: String, CodingKey {
        case name, plates, warnings
        case printerModel = "printer_model"
        case nozzleDiameters = "nozzle_diameters"
    }

    init(name: String, printerModel: String = "", nozzleDiameters: [Double] = [], plates: [PlateMeta] = [], warnings: [String] = []) {
        self.name = name
        self.printerModel = printerModel
        self.nozzleDiameters = nozzleDiameters
        self.plates = plates
        self.warnings = warnings
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        printerModel = try c.decodeIfPresent(String.self, forKey: .printerModel) ?? ""
        nozzleDiameters = try c.decodeIfPresent([Double].self, forKey: .nozzleDiameters) ?? []
        plates = try c.decodeIfPresent([PlateMeta].self, forKey: .plates) ?? []
        warnings = try c.decodeIfPresent([String].self, forKey: .warnings) ?? []
    }

    var isPrintable: Bool { plates.contains { $0.sliced } }
}

/// The meta endpoint answers 200 with the data, or 202 while the bridge still copies the file from the printer.
nonisolated enum MetaResult: Sendable, Equatable {
    case ready(FileMeta)
    case fetching
}

nonisolated struct UploadJob: Decodable, Sendable, Equatable {
    enum State: String, Sendable {
        case received, validating, transferring, done, failed, unknown
    }

    let id: String
    let name: String
    let state: State
    let bytesSent: Int64
    let bytesTotal: Int64
    let error: String?
    /// Where the file went (usb, or emmc without SD/USB); nil from an older bridge.
    let storage: FileStorage?

    enum CodingKeys: String, CodingKey {
        case name, state, error, storage
        case id = "upload_id"
        case bytesSent = "bytes_sent"
        case bytesTotal = "bytes_total"
    }

    init(id: String, name: String, state: State, bytesSent: Int64 = 0, bytesTotal: Int64 = 0, error: String? = nil,
         storage: FileStorage? = nil) {
        self.id = id
        self.name = name
        self.state = state
        self.bytesSent = bytesSent
        self.bytesTotal = bytesTotal
        self.error = error
        self.storage = storage
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        state = State(rawValue: try c.decodeIfPresent(String.self, forKey: .state) ?? "") ?? .unknown
        bytesSent = try c.decodeIfPresent(Int64.self, forKey: .bytesSent) ?? 0
        bytesTotal = try c.decodeIfPresent(Int64.self, forKey: .bytesTotal) ?? 0
        error = try c.decodeIfPresent(String.self, forKey: .error)
        storage = try c.decodeIfPresent(String.self, forKey: .storage).flatMap(FileStorage.init(rawValue:))
    }

    var isTerminal: Bool { state == .done || state == .failed }

    /// 0...1 progress of the bridge-to-printer leg.
    var fraction: Double {
        guard bytesTotal > 0 else { return state == .done ? 1 : 0 }
        return min(1, max(0, Double(bytesSent) / Double(bytesTotal)))
    }
}

/// The 202 answer to an upload: a job to poll, plus the parsed metadata of the file.
nonisolated struct UploadAccepted: Decodable, Sendable, Equatable {
    let id: String
    let name: String
    let state: UploadJob.State
    let meta: FileMeta?

    enum CodingKeys: String, CodingKey {
        case name, state, meta
        case id = "upload_id"
    }

    init(id: String, name: String, state: UploadJob.State, meta: FileMeta? = nil) {
        self.id = id
        self.name = name
        self.state = state
        self.meta = meta
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        state = UploadJob.State(rawValue: try c.decodeIfPresent(String.self, forKey: .state) ?? "") ?? .unknown
        meta = try? c.decodeIfPresent(FileMeta.self, forKey: .meta)
    }
}

/// Files-specific failures that are not bridge error codes.
nonisolated enum FilesError: Error, Equatable {
    /// The bridge answered 202: it is still copying the 3MF from the printer. Ask again later.
    case notReady
    /// A thumbnail answer that is not a PNG.
    case notPNG

    static let pngSignature = Data([0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A])
}
