import Foundation

/// One on/off printer option. `enabled` is nil while the printer report does not show it (LIVE).
nonisolated struct PrinterOption: Decodable, Sendable, Equatable, Identifiable {
    let key: String
    let enabled: Bool?
    var id: String { key }

    init(key: String, enabled: Bool?) {
        self.key = key
        self.enabled = enabled
    }
}

nonisolated struct PrinterOptions: Decodable, Sendable, Equatable {
    let options: [PrinterOption]
    let calibrations: [String]

    init(options: [PrinterOption], calibrations: [String]) {
        self.options = options
        self.calibrations = calibrations
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        options = try c.decodeIfPresent([PrinterOption].self, forKey: .options) ?? []
        calibrations = try c.decodeIfPresent([String].self, forKey: .calibrations) ?? []
    }

    enum CodingKeys: String, CodingKey { case options, calibrations }
}

nonisolated struct OptionRequest: Encodable, Sendable, Equatable {
    let option: String
    let enabled: Bool
}

nonisolated struct CalibrationRequest: Encodable, Sendable, Equatable {
    let kind: String
    let confirm: Bool
    let plateClear: Bool

    enum CodingKeys: String, CodingKey {
        case kind, confirm
        case plateClear = "plate_clear"
    }
}

nonisolated struct HistoryFilament: Decodable, Sendable, Equatable {
    let type: String
    let color: String?

    var rgb: RGB? {
        guard let color, color.count == 6 || color.count == 8, let value = UInt32(color.prefix(6), radix: 16) else { return nil }
        return RGB(hex: value)
    }
}

nonisolated struct HistoryEntry: Decodable, Sendable, Equatable, Identifiable {
    enum Result: String, Sendable { case success, failed, stopped, unknown }

    let id: String
    let file: String
    let plate: Int
    let startedAt: Date?
    let endedAt: Date?
    let durationSeconds: Int
    let result: Result
    let filaments: [HistoryFilament]

    enum CodingKeys: String, CodingKey {
        case id, file, plate, result, filaments
        case startedAt = "started_at"
        case endedAt = "ended_at"
        case durationSeconds = "duration_sec"
    }

    init(id: String, file: String, plate: Int = 1, startedAt: Date? = nil, endedAt: Date? = nil, durationSeconds: Int = 0,
         result: Result = .success, filaments: [HistoryFilament] = []) {
        self.id = id
        self.file = file
        self.plate = plate
        self.startedAt = startedAt
        self.endedAt = endedAt
        self.durationSeconds = durationSeconds
        self.result = result
        self.filaments = filaments
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        file = try c.decodeIfPresent(String.self, forKey: .file) ?? ""
        plate = try c.decodeIfPresent(Int.self, forKey: .plate) ?? 1
        startedAt = try c.decodeIfPresent(String.self, forKey: .startedAt).flatMap(WireDate.parse)
        endedAt = try c.decodeIfPresent(String.self, forKey: .endedAt).flatMap(WireDate.parse)
        durationSeconds = try c.decodeIfPresent(Int.self, forKey: .durationSeconds) ?? 0
        result = Result(rawValue: try c.decodeIfPresent(String.self, forKey: .result) ?? "") ?? .unknown
        filaments = try c.decodeIfPresent([HistoryFilament].self, forKey: .filaments) ?? []
    }
}

nonisolated struct HistoryList: Decodable, Sendable, Equatable {
    let entries: [HistoryEntry]

    init(entries: [HistoryEntry]) { self.entries = entries }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        entries = try c.decodeIfPresent([HistoryEntry].self, forKey: .entries) ?? []
    }

    enum CodingKeys: String, CodingKey { case entries }
}
