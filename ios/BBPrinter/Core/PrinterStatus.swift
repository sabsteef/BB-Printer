import Foundation

/// What the bridge streams: connection flag plus the merged raw printer report.
nonisolated struct Snapshot: Decodable, Sendable, Equatable {
    let connected: Bool
    let state: JSONValue
}

/// The fields the dashboard shows, read from the raw `print` report (key names verified on an H2D).
nonisolated struct PrinterStatus: Sendable, Equatable {
    enum JobState: Equatable, Sendable {
        case idle, preparing, running, paused, finished, failed
        case other(String)

        init(raw: String?) {
            switch raw?.uppercased() {
            case nil, "IDLE": self = .idle
            case "PREPARE", "SLICING", "INIT": self = .preparing
            case "RUNNING": self = .running
            case "PAUSE": self = .paused
            case "FINISH": self = .finished
            case "FAILED": self = .failed
            case let value?: self = .other(value)
            }
        }

        var title: String {
            switch self {
            case .idle: String(localized: "Ready")
            case .preparing: String(localized: "Preparing")
            case .running: String(localized: "Printing")
            case .paused: String(localized: "Paused")
            case .finished: String(localized: "Print complete")
            case .failed: String(localized: "Print failed")
            case .other(let raw): raw.capitalized
            }
        }

        var isActive: Bool { self == .running || self == .paused || self == .preparing }
    }

    struct Temperature: Equatable, Sendable {
        let current: Double
        let target: Double?
    }

    struct Extruder: Equatable, Sendable, Identifiable {
        let id: Int
        let temperature: Temperature
        let isActive: Bool
        var loadedTray: TrayRef? = nil
    }

    let jobState: JobState
    let jobName: String?
    let percent: Int?
    /// How far the printer is with loading the file (`gcode_file_prepare_percent`); only means something while preparing.
    let preparePercent: Int?
    let remainingMinutes: Int?
    let layer: Int?
    let totalLayers: Int?
    let extruders: [Extruder]
    let bed: Temperature?
    let chamberLightOn: Bool?
    let speedLevel: PrinterCommand.SpeedLevel?
    let errorCount: Int
    /// Nonzero `print_error` code, if any.
    let printError: Int?
    let ams: AMSStatus
    /// Nozzle diameter in mm as the printer reports it ("0.4"); one value for all nozzles.
    let nozzleDiameter: String?
    /// Chamber temperature; the target only exists on printers with an active chamber heater (H2D `device.ctc`).
    let chamber: Temperature?
    let hasChamberHeater: Bool
    let fans: FanSpeeds
    /// All of X, Y and Z homed (`home_flag` bits 0-2, read as unsigned 32-bit); false when unknown.
    let isHomed: Bool
    /// `ams_status` high byte 1 (0x1xx): a filament change is running and the nozzle may stay hot.
    let filamentChangeActive: Bool
    /// The plate on the heated bed as the printer detects it; nil when it reports none.
    let plate: BuildPlate?
    /// The printer's flow calibration table (bridge `pa_cali`); empty until received.
    let calibrations: [FlowCalibration]

    /// The progress to show: loading the file while the printer prepares, the print itself after that.
    var shownPercent: Int {
        jobState == .preparing ? (preparePercent ?? percent ?? 0) : (percent ?? 0)
    }

    /// The spool the active extruder is fed from.
    var activeTray: TrayRef? {
        extruders.first(where: \.isActive)?.loadedTray
    }

    /// Changes whenever the set of reported problems changes; used to refetch their texts. A pause counts: the bridge
    /// then also reports the codes the user muted.
    var problemSignature: String {
        "\(errorCount)-\(printError ?? 0)-\(jobState == .paused)"
    }

    init(state: JSONValue) {
        let print = state["print"]
        jobState = JobState(raw: print?["gcode_state"]?.string)
        jobName = print?["subtask_name"]?.string.flatMap { $0.isEmpty ? nil : $0 }
        percent = print?["mc_percent"]?.int
        preparePercent = print?["gcode_file_prepare_percent"]?.int.map { min(100, max(0, $0)) }
        remainingMinutes = print?["mc_remaining_time"]?.int
        layer = print?["layer_num"]?.int
        totalLayers = print?["total_layer_num"]?.int
        extruders = Self.parseExtruders(print)
        bed = Self.temperature(print, current: "bed_temper", target: "bed_target_temper")
        chamberLightOn = Self.lightMode(print, node: "chamber_light").map { $0 == "on" }
        speedLevel = print?["spd_lvl"]?.int.flatMap(PrinterCommand.SpeedLevel.init(rawValue:))
        let printError = print?["print_error"]?.int ?? 0
        self.printError = printError != 0 ? printError : nil
        errorCount = (print?["hms"]?.array?.count ?? 0) + (printError != 0 ? 1 : 0)
        ams = AMSStatus(print: print)
        nozzleDiameter = print?["nozzle_diameter"]?.string.flatMap { $0.isEmpty ? nil : $0 }
        let ctc = print?["device"]?["ctc"]
        hasChamberHeater = ctc != nil
        fans = FanSpeeds(print: print)
        isHomed = Self.homed(print?["home_flag"]?.int)
        filamentChangeActive = print?["ams_status"]?.int.map { ($0 >> 8) & 0xFF == 1 } ?? false
        chamber = Self.chamberTemperature(print, ctc: ctc)
        plate = BuildPlate(code: print?["device"]?["plate"]?["cur_id"]?.string)
        calibrations = FlowCalibration.table(state)
    }

    /// Multi-nozzle printers (H2D) report each extruder under `device.extruder.info` with
    /// `temp = target << 16 | current`; the active index sits in bits 4-7 of `device.extruder.state`
    /// (bit layout as used by the community Home Assistant integration). Others use the legacy fields.
    private static func parseExtruders(_ print: JSONValue?) -> [Extruder] {
        let device = print?["device"]?["extruder"]
        let info: [JSONValue] = device?["info"]?.array ?? []
        guard !info.isEmpty else {
            guard let legacy = temperature(print, current: "nozzle_temper", target: "nozzle_target_temper") else { return [] }
            return [Extruder(id: 0, temperature: legacy, isActive: true)]
        }
        let active = device?["state"]?.int.map { ($0 >> 4) & 0xF }
        return info.compactMap { entry -> Extruder? in
            guard let id = entry["id"]?.int, let packed = entry["temp"]?.int else { return nil }
            let target = Double((packed >> 16) & 0xFFFF)
            let temperature = Temperature(current: Double(packed & 0xFFFF), target: target > 0 ? target : nil)
            return Extruder(id: id, temperature: temperature, isActive: id == active,
                            loadedTray: TrayRef(packed: entry["snow"]?.int))
        }
    }

    /// H2D: `device.ctc.info.temp` packs `target << 16 | current` like the extruders (LIVE: unconfirmed key);
    /// other printers only report `chamber_temper`.
    private static func chamberTemperature(_ print: JSONValue?, ctc: JSONValue?) -> Temperature? {
        if let packed = ctc?["info"]?["temp"]?.int {
            let target = Double((packed >> 16) & 0xFFFF)
            return Temperature(current: Double(packed & 0xFFFF), target: target > 0 ? target : nil)
        }
        return temperature(print, current: "chamber_temper", target: "ctt_target_temper")
    }

    /// The report value is a signed 32-bit number (an idle printer showed a negative one): mask as unsigned.
    static func homed(_ flag: Int?) -> Bool {
        guard let flag else { return false }
        return UInt32(truncatingIfNeeded: flag) & 0b111 == 0b111
    }

    private static func lightMode(_ print: JSONValue?, node: String) -> String? {
        let lights: [JSONValue] = print?["lights_report"]?.array ?? []
        let light: JSONValue? = lights.first { $0["node"]?.string == node }
        return light?["mode"]?.string
    }

    private static func temperature(_ print: JSONValue?, current: String, target: String) -> Temperature? {
        guard let value = print?[current]?.number else { return nil }
        let goal = print?[target]?.number
        return Temperature(current: value, target: goal.flatMap { $0 > 0 ? $0 : nil })
    }
}
