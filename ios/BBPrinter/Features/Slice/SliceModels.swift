import Foundation

// Wire types of the NAS slicer API (notes/architecture/2026-11-30-nas-slicer.md section 7).
// Decoding is lenient: a missing optional field never fails the whole response.

/// One preset the slicer offers (`GET /api/v1/slicer/presets`).
nonisolated struct SlicerPreset: Decodable, Sendable, Equatable, Identifiable {
    enum Kind: String, Sendable { case process, filament }

    let id: String
    let kind: Kind?
    let name: String
    /// Nozzle diameter in mm the preset is made for; nil when it fits any.
    let nozzle: Double?
    let layerHeight: Double?
    /// Short label such as "Standard" or "Balanced Strength".
    let quality: String?
    let filamentType: String?
    /// Bambu filament id (the printer's `tray_info_idx`) this preset belongs to.
    let filamentID: String?
    /// True for filaments that only work from the external spool (TPU).
    let externalOnly: Bool
    let isDefault: Bool
    /// Build plates this filament may be printed on (bridge rule); empty = any.
    let bedTypesOK: [String]
    /// Nozzle band of a filament as the bridge accepts it; nil when not sent.
    var tempMin: Int? = nil
    var tempMax: Int? = nil

    /// Whether the filament may be printed on the plate.
    func fits(_ bed: PrintBedType) -> Bool { bedTypesOK.isEmpty || bedTypesOK.contains(bed.rawValue) }

    enum CodingKeys: String, CodingKey {
        case id, kind, name, nozzle, quality
        case layerHeight = "layer_height"
        case filamentType = "filament_type"
        case filamentID = "filament_id"
        case externalOnly = "external_only"
        case isDefault = "default"
        case bedTypesOK = "bed_types_ok"
        case tempMin = "temp_min", tempMax = "temp_max"
    }

    init(id: String, kind: Kind?, name: String, nozzle: Double? = nil, layerHeight: Double? = nil, quality: String? = nil,
         filamentType: String? = nil, filamentID: String? = nil, externalOnly: Bool = false, isDefault: Bool = false,
         bedTypesOK: [String] = [], tempMin: Int? = nil, tempMax: Int? = nil) {
        self.id = id
        self.kind = kind
        self.name = name
        self.nozzle = nozzle
        self.layerHeight = layerHeight
        self.quality = quality
        self.filamentType = filamentType
        self.filamentID = filamentID
        self.externalOnly = externalOnly
        self.isDefault = isDefault
        self.bedTypesOK = bedTypesOK
        self.tempMin = tempMin
        self.tempMax = tempMax
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        kind = try c.decodeIfPresent(String.self, forKey: .kind).flatMap(Kind.init(rawValue:))
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? id
        nozzle = Self.number(c, .nozzle)
        layerHeight = Self.number(c, .layerHeight)
        quality = try c.decodeIfPresent(String.self, forKey: .quality)
        filamentType = try c.decodeIfPresent(String.self, forKey: .filamentType)
        filamentID = try c.decodeIfPresent(String.self, forKey: .filamentID)
        externalOnly = try c.decodeIfPresent(Bool.self, forKey: .externalOnly) ?? false
        isDefault = try c.decodeIfPresent(Bool.self, forKey: .isDefault) ?? false
        bedTypesOK = (try? c.decodeIfPresent([String].self, forKey: .bedTypesOK)) ?? []
        tempMin = Self.number(c, .tempMin).map { Int($0.rounded()) }
        tempMax = Self.number(c, .tempMax).map { Int($0.rounded()) }
    }
}

nonisolated extension SlicerPreset {
    /// The bridge sends some numbers as text ("0.4"); accept both, and treat anything else as absent.
    fileprivate static func number(_ c: KeyedDecodingContainer<CodingKeys>, _ key: CodingKeys) -> Double? {
        if let d = try? c.decodeIfPresent(Double.self, forKey: key) { return d }
        return (try? c.decodeIfPresent(String.self, forKey: key)).flatMap { $0.flatMap(Double.init) }
    }
}

nonisolated struct SlicerPresets: Decodable, Sendable, Equatable {
    let presets: [SlicerPreset]
    /// Build plates the slicer accepts; unknown names are dropped.
    let bedTypes: [PrintBedType]

    var processes: [SlicerPreset] { presets.filter { $0.kind == .process } }
    var filaments: [SlicerPreset] { presets.filter { $0.kind == .filament } }

    enum CodingKeys: String, CodingKey {
        case presets
        case bedTypes = "bed_types"
    }

    init(presets: [SlicerPreset], bedTypes: [PrintBedType] = PrintBedType.allCases) {
        self.presets = presets
        self.bedTypes = bedTypes
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        presets = try c.decodeIfPresent([SlicerPreset].self, forKey: .presets) ?? []
        let names = try c.decodeIfPresent([String].self, forKey: .bedTypes)
        bedTypes = names.map { $0.compactMap(PrintBedType.init(rawValue:)) } ?? PrintBedType.allCases
    }
}

/// One colour (filament slot) of a plate the slicer must assign a spool and preset to.
nonisolated struct SliceColour: Decodable, Sendable, Equatable {
    let type: String
    /// RRGGBB or RRGGBBAA, with or without "#"; nil when unknown.
    let color: String?

    init(type: String, color: String?) {
        self.type = type
        self.color = color
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        type = try c.decodeIfPresent(String.self, forKey: .type) ?? ""
        color = try c.decodeIfPresent(String.self, forKey: .color)
    }

    enum CodingKeys: String, CodingKey { case type, color }
}

nonisolated struct SlicePlate: Decodable, Sendable, Equatable, Identifiable {
    let index: Int
    let colours: [SliceColour]
    /// 1-based filament numbers the objects on this plate use; nil when the bridge does not say (every colour counts).
    let used: [Int]?
    var id: Int { index }

    enum CodingKeys: String, CodingKey {
        case index, used
        case colours = "filaments"
    }

    init(index: Int, colours: [SliceColour], used: [Int]? = nil) {
        self.index = index
        self.colours = colours
        self.used = used
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        index = try c.decode(Int.self, forKey: .index)
        colours = try c.decodeIfPresent([SliceColour].self, forKey: .colours) ?? []
        used = try? c.decodeIfPresent([Int].self, forKey: .used)
    }

    /// Filament numbers that need a spool: the used ones inside the colour list, else all of them.
    var requiredIndexes: [Int] {
        let all = Array(1...max(1, colours.count))
        guard let used else { return all }
        let valid = all.filter(used.contains)
        return valid.isEmpty ? all : valid
    }
}

/// What `POST /api/v1/slices/inputs` returns for an uploaded STL or 3MF.
nonisolated struct SliceInput: Decodable, Sendable, Equatable {
    let id: String
    let name: String
    let plates: [SlicePlate]

    enum CodingKeys: String, CodingKey {
        case name, plates
        case id = "input_id"
    }

    init(id: String, name: String, plates: [SlicePlate]) {
        self.id = id
        self.name = name
        self.plates = plates
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        plates = try c.decodeIfPresent([SlicePlate].self, forKey: .plates) ?? []
    }
}

/// Where the geometry comes from.
nonisolated enum SliceSource: Sendable, Equatable, Encodable {
    case makerWorld(instanceID: Int64)
    case input(id: String)

    enum CodingKeys: String, CodingKey {
        case type
        case instanceID = "instance_id"
        case inputID = "input_id"
    }

    func encode(to encoder: any Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        switch self {
        case .makerWorld(let id):
            try c.encode("makerworld", forKey: .type)
            try c.encode(id, forKey: .instanceID)
        case .input(let id):
            try c.encode("input", forKey: .type)
            try c.encode(id, forKey: .inputID)
        }
    }
}

nonisolated struct SliceFilamentChoice: Encodable, Sendable, Equatable {
    struct Tray: Encodable, Sendable, Equatable {
        let amsID: Int
        let slotID: Int
        enum CodingKeys: String, CodingKey {
            case amsID = "ams_id"
            case slotID = "slot_id"
        }
    }

    let index: Int
    let presetID: String
    let tray: Tray

    enum CodingKeys: String, CodingKey {
        case index, tray
        case presetID = "preset_id"
    }
}

/// Body of `POST /api/v1/slices`.
nonisolated struct SliceRequest: Encodable, Sendable, Equatable {
    let source: SliceSource
    let plate: Int
    let processID: String
    let bedType: PrintBedType
    let filaments: [SliceFilamentChoice]
    /// Support on; nil (left out) keeps the preset's setting, which is off. Older bridges refuse the field.
    var support: Bool?

    enum CodingKeys: String, CodingKey {
        case source, plate, filaments, support
        case processID = "process_id"
        case bedType = "bed_type"
    }
}

nonisolated struct SliceCreated: Decodable, Sendable, Equatable {
    let id: String
    enum CodingKeys: String, CodingKey { case id = "slice_id" }
}

nonisolated enum SliceState: String, Sendable, Equatable, CaseIterable {
    case queued, fetching, preparing, slicing, validating, uploading, done, failed, canceled
    /// A state this app does not know (newer bridge): keep polling.
    case unknown

    init(wire: String) { self = SliceState(rawValue: wire) ?? .unknown }

    var isTerminal: Bool { self == .done || self == .failed || self == .canceled }

    /// The steps shown as a list, in order.
    static let steps: [SliceState] = [.fetching, .preparing, .slicing, .validating, .uploading]
}

nonisolated struct SliceResult: Decodable, Sendable, Equatable {
    let uploadID: String?
    /// File name on the printer storage.
    let name: String
    let size: Int64
    /// Nozzle each filament needs, in the printer's numbering (0 right, 1 left, -1 unknown). Empty when absent.
    let extruders: [Int]
    /// Storage the file was put in ("usb" when absent, older bridge).
    var storage: FileStorage = .usb

    enum CodingKeys: String, CodingKey {
        case name, size, extruders, storage
        case uploadID = "upload_id"
    }

    init(uploadID: String? = nil, name: String, size: Int64 = 0, extruders: [Int] = [], storage: FileStorage = .usb) {
        self.uploadID = uploadID
        self.name = name
        self.size = size
        self.extruders = extruders
        self.storage = storage
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        uploadID = try c.decodeIfPresent(String.self, forKey: .uploadID)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        size = try c.decodeIfPresent(Int64.self, forKey: .size) ?? 0
        extruders = (try? c.decodeIfPresent([Int].self, forKey: .extruders)) ?? []
        storage = (try? c.decodeIfPresent(String.self, forKey: .storage)).flatMap { $0.flatMap(FileStorage.init(rawValue:)) } ?? .usb
    }
}

nonisolated struct SliceStatus: Decodable, Sendable, Equatable {
    struct Failure: Decodable, Sendable, Equatable {
        let code: String
        let message: String?
    }

    let id: String
    let state: SliceState
    let elapsedSeconds: Int
    let engine: String?
    let result: SliceResult?
    let error: Failure?

    enum CodingKeys: String, CodingKey {
        case state, engine, result, error
        case id = "slice_id"
        case elapsedSeconds = "elapsed_s"
    }

    init(id: String, state: SliceState, elapsedSeconds: Int = 0, engine: String? = nil, result: SliceResult? = nil, error: Failure? = nil) {
        self.id = id
        self.state = state
        self.elapsedSeconds = elapsedSeconds
        self.engine = engine
        self.result = result
        self.error = error
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decodeIfPresent(String.self, forKey: .id) ?? ""
        state = SliceState(wire: try c.decode(String.self, forKey: .state))
        elapsedSeconds = try c.decodeIfPresent(Int.self, forKey: .elapsedSeconds) ?? 0
        engine = try c.decodeIfPresent(String.self, forKey: .engine)
        result = try c.decodeIfPresent(SliceResult.self, forKey: .result)
        error = try c.decodeIfPresent(Failure.self, forKey: .error)
    }
}

/// A refusal from the slice endpoints that carries the slicer's own `code` (for example `slicer_busy`).
nonisolated struct SliceFailure: Error, Equatable, Sendable {
    let code: String
    /// The bridge's own explanation (English), shown when the code has no text of its own.
    var message: String? = nil
}
