import Foundation

/// One plate filament (1-based id from the 3MF) assigned to a tray: AMS 0-3, AMS HT 128-135 or external 254/255.
nonisolated struct PrintMapEntry: Codable, Sendable, Equatable, Hashable {
    let filamentID: Int
    let amsID: Int
    let slotID: Int

    enum CodingKeys: String, CodingKey {
        case filamentID = "filament_id"
        case amsID = "ams_id"
        case slotID = "slot_id"
    }
}

/// Bridge value for the calibration choices that can be left to the printer.
nonisolated enum PrintTriState: String, Codable, Sendable, CaseIterable {
    case auto, on, off
}

/// `options` of POST /api/v1/prints. Every field is always sent, so the bridge never has to guess a default.
nonisolated struct PrintOptions: Encodable, Sendable, Equatable {
    var bedLeveling = PrintTriState.auto
    var flowCalibration = PrintTriState.auto
    var vibrationCalibration = true
    var firstLayerInspection = true
    var timelapse = false
    var nozzleOffsetCalibration = PrintTriState.auto
    /// Only set after an explicit extra confirmation; the bridge logs it.
    var allowMaterialMismatch = false

    enum CodingKeys: String, CodingKey {
        case bedLeveling = "bed_leveling"
        case flowCalibration = "flow_calibration"
        case vibrationCalibration = "vibration_calibration"
        case firstLayerInspection = "first_layer_inspection"
        case timelapse
        case nozzleOffsetCalibration = "nozzle_offset_calibration"
        case allowMaterialMismatch = "allow_material_mismatch"
    }
}

/// Build plate types a print start may name; raw values are the bridge's allow-list (`print.project_file` bed_type).
nonisolated enum PrintBedType: String, Codable, Sendable, CaseIterable, Identifiable {
    case cool = "cool_plate"
    case engineering = "eng_plate"
    case highTemp = "hot_plate"
    case textured = "textured_plate"
    case superTack = "supertack_plate"

    var id: String { rawValue }

    /// Plate names stay as they are on the plate itself.
    var name: String {
        switch self {
        case .cool: "Cool Plate"
        case .engineering: "Engineering Plate"
        case .highTemp: "Smooth PEI / High Temp Plate"
        case .textured: "Textured PEI Plate"
        case .superTack: "SuperTack Plate"
        }
    }
}

/// Body of POST /api/v1/prints. Field names are exact: the bridge refuses unknown or differently cased keys.
nonisolated struct PrintStartRequest: Encodable, Sendable, Equatable {
    let storage: String
    let dir: String
    let name: String
    let plate: Int
    let mapping: [PrintMapEntry]
    let options: PrintOptions
    let bedClearConfirmed: Bool
    /// Single-use token from the preview this start is based on.
    let confirmToken: String
    let nozzleUnverifiedAck: Bool
    /// Build plate in the printer; nil leaves it to the file (the key is then left out).
    var bedType: PrintBedType?
    /// Only true when `bedType` differs from the plate type the file was sliced for.
    var bedTypeMismatchAck = false

    enum CodingKeys: String, CodingKey {
        case storage, dir, name, plate, mapping, options
        case bedType = "bed_type"
        case bedTypeMismatchAck = "bed_type_mismatch_ack"
        case bedClearConfirmed = "bed_clear_confirmed"
        case confirmToken = "confirm_token"
        case nozzleUnverifiedAck = "nozzle_unverified_ack"
    }
}

nonisolated struct PrintWarning: Decodable, Sendable, Equatable {
    let code: String
    let filamentID: Int?

    enum CodingKeys: String, CodingKey {
        case code
        case filamentID = "filament_id"
    }

    init(code: String, filamentID: Int? = nil) {
        self.code = code
        self.filamentID = filamentID
    }
}

/// GET /api/v1/prints/preview: the suggested mapping plus the single-use token a start must carry.
nonisolated struct PrintPreview: Decodable, Sendable, Equatable {
    let plate: Int
    let mapping: [PrintMapEntry]
    let warnings: [PrintWarning]
    let confirmToken: String
    let expiresInSeconds: Int
    /// Plate type the file was sliced for; nil when the file does not say (or names an unlisted plate).
    let bedType: PrintBedType?
    /// The plate types the bridge accepts.
    let bedTypes: [PrintBedType]

    enum CodingKeys: String, CodingKey {
        case plate, mapping, warnings
        case bedType = "bed_type"
        case bedTypes = "bed_types"
        case confirmToken = "confirm_token"
        case expiresInSeconds = "expires_in_s"
    }

    init(plate: Int, mapping: [PrintMapEntry], warnings: [PrintWarning] = [], confirmToken: String, expiresInSeconds: Int = 120,
         bedType: PrintBedType? = nil, bedTypes: [PrintBedType] = PrintBedType.allCases) {
        self.bedType = bedType
        self.bedTypes = bedTypes
        self.plate = plate
        self.mapping = mapping
        self.warnings = warnings
        self.confirmToken = confirmToken
        self.expiresInSeconds = expiresInSeconds
    }

    /// A Go nil slice arrives as `null`.
    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        plate = try c.decode(Int.self, forKey: .plate)
        mapping = try c.decodeIfPresent([PrintMapEntry].self, forKey: .mapping) ?? []
        warnings = try c.decodeIfPresent([PrintWarning].self, forKey: .warnings) ?? []
        confirmToken = try c.decode(String.self, forKey: .confirmToken)
        expiresInSeconds = try c.decodeIfPresent(Int.self, forKey: .expiresInSeconds) ?? 120
        // Strings, not the enum: a plate type this app does not know must not fail the whole preview.
        bedType = try c.decodeIfPresent(String.self, forKey: .bedType).flatMap(PrintBedType.init(rawValue:))
        let names = try c.decodeIfPresent([String].self, forKey: .bedTypes)
        bedTypes = names.map { $0.compactMap(PrintBedType.init(rawValue:)) } ?? PrintBedType.allCases
    }
}

/// 202 answer of POST /api/v1/prints.
nonisolated struct PrintResult: Decodable, Sendable, Equatable {
    let status: String
    let subtaskName: String
    let plate: Int
    let warnings: [PrintWarning]

    enum CodingKeys: String, CodingKey {
        case status, plate, warnings
        case subtaskName = "subtask_name"
    }

    init(status: String = "sent", subtaskName: String, plate: Int, warnings: [PrintWarning] = []) {
        self.status = status
        self.subtaskName = subtaskName
        self.plate = plate
        self.warnings = warnings
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        status = try c.decode(String.self, forKey: .status)
        subtaskName = try c.decodeIfPresent(String.self, forKey: .subtaskName) ?? ""
        plate = try c.decode(Int.self, forKey: .plate)
        warnings = try c.decodeIfPresent([PrintWarning].self, forKey: .warnings) ?? []
    }
}

/// A refusal of the print endpoints that keeps the bridge's `code` and `reason` (BridgeError drops the
/// reason of 422 and 503). Login problems stay `BridgeError`, so `requiresLogin` keeps working.
nonisolated struct PrintFailure: Error, Equatable {
    let status: Int
    let code: String?
    let reason: String?
    let message: String
    let retryAfter: Int?

    private struct Body: Decodable {
        let error: String?
        let code: String?
        let reason: String?
    }

    static func make(status: Int, body: Data, retryAfter: Int? = nil) -> any Error {
        let decoded = try? JSONDecoder().decode(Body.self, from: body)
        let authCodes: Set<String> = ["unauthorized", "login_required", "device_revoked"]
        if status == 401 || (status == 403 && decoded == nil) || authCodes.contains(decoded?.code ?? "") {
            return BridgeError.from(status: status, body: body, retryAfter: retryAfter)
        }
        return PrintFailure(status: status, code: decoded?.code, reason: decoded?.reason,
                            message: decoded?.error ?? "", retryAfter: retryAfter)
    }

    /// The bridge only registers POST /api/v1/prints when print start is switched on; otherwise its router
    /// answers 404 without the JSON error body every real refusal carries.
    var isStartDisabled: Bool { status == 404 && code == nil }

    /// Most specific machine-readable key: the reason when there is one, else the code.
    var key: String { reason ?? code ?? "" }
}
