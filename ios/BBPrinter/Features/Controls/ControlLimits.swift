import Foundation

/// What a temperature tile can set. Limits mirror the bridge (it enforces them again, with per-material caps).
nonisolated enum TemperatureTarget: Hashable, Sendable, Identifiable {
    case nozzle(Int)  // extruder id: 0 right (main), 1 left
    case bed
    case chamber

    var id: String {
        switch self {
        case .nozzle(let extruder): "nozzle-\(extruder)"
        case .bed: "bed"
        case .chamber: "chamber"
        }
    }

    /// Allowed targets besides 0 (off).
    var range: ClosedRange<Int> {
        switch self {
        case .nozzle: 150...300
        case .bed: 30...120
        case .chamber: 40...65
        }
    }

    var step: Int { 5 }

    /// Explanation next to the illustration in the temperature sheet.
    var explanation: String {
        switch self {
        case .nozzle: String(localized: "The nozzle heats the filament to the set temperature for printing or feeding.")
        case .bed: String(localized: "The bed holds this temperature during printing for better adhesion.")
        case .chamber: String(localized: "Low chamber temperature for PLA and PETG, high for ABS, ASA, PC and PA.")
        }
    }

    var presets: [Int] {
        switch self {
        case .nozzle: [200, 220, 250, 280]
        case .bed: [35, 45, 90, 120]
        case .chamber: [40, 50, 60]
        }
    }

    var title: String {
        switch self {
        case .nozzle(let extruder): extruder == 0 ? String(localized: "Right nozzle temperature") : String(localized: "Left nozzle temperature")
        case .bed: String(localized: "Heated bed temperature")
        case .chamber: String(localized: "Chamber temperature")
        }
    }

    /// Hint under the stepper.
    var limitHint: String {
        String(localized: "Allowed: \(range.lowerBound)–\(range.upperBound)° or off.")
    }

    func isValid(_ temp: Int) -> Bool { temp == 0 || range.contains(temp) }

    /// Next value for the stepper; walks off -> lower bound -> ... -> upper bound.
    func stepped(_ temp: Int, by direction: Int) -> Int {
        if direction > 0 {
            if temp < range.lowerBound { return range.lowerBound }
            return min(range.upperBound, temp + step)
        }
        if temp <= range.lowerBound { return 0 }
        return max(range.lowerBound, temp - step)
    }

    func action(temp: Int) -> any BridgeAction {
        switch self {
        case .nozzle(let extruder): ControlAction.NozzleTemp(extruder: extruder, temp: temp)
        case .bed: ControlAction.BedTemp(temp: temp)
        case .chamber: ControlAction.ChamberTemp(temp: temp)
        }
    }
}

nonisolated enum ControlFan: String, CaseIterable, Identifiable, Sendable {
    case part, aux, chamber
    var id: String { rawValue }

    var title: String {
        switch self {
        case .part: String(localized: "Part")
        case .aux: String(localized: "Auxiliary (Aux)")
        case .chamber: String(localized: "Chamber")
        }
    }

    static let step = 10
}

nonisolated enum JogAxis: String, CaseIterable, Sendable {
    case x, y, z

    /// Fixed step sizes in mm; the bridge accepts exactly these.
    var steps: [Double] { self == .z ? [0.1, 1, 10] : [1, 10] }

    /// Z minus raises the bed towards the nozzle: steps above this need the plate-is-empty confirmation.
    static let zMinusConfirmStep = 1.0

    /// All steps of the axis are allowed in both directions; see `needsPlateClear` for the 10 mm bed-up move.
    func steps(for direction: JogDirection) -> [Double] { steps }

    func needsPlateClear(_ direction: JogDirection, step: Double) -> Bool {
        self == .z && direction == .minus && step > Self.zMinusConfirmStep
    }
}

nonisolated enum JogDirection: String, Sendable { case plus, minus }

nonisolated extension ControlAction.Jog {
    init(_ axis: JogAxis, _ direction: JogDirection, step: Double, plateClear: Bool? = nil) {
        self.init(axis: axis.rawValue, dir: direction.rawValue, step: step, plateClear: plateClear)
    }
}

nonisolated extension PrinterStatus {
    /// Fan speeds in percent, rounded to the 10 % steps of the control. Sources, best first:
    /// 1. `device.airduct.parts[]`: `func` 0 = part, 1 = aux, 2 = chamber, `state` is a percentage (LIVE: func 2 showed
    ///    20 while `big_fan2_speed` was "3" = 3/15 and `fan_gear` byte 2 was 0x33 = 51/255; func 0 and 1 follow the
    ///    same order, unconfirmed on the H2D; func 4 is not a control fan and is ignored).
    /// 2. `fan_gear`: packed bytes part | aux << 8 | chamber << 16, each 0-255 (LIVE).
    /// 3. `cooling_fan_speed`, `big_fan1_speed`, `big_fan2_speed`: a 0-15 gear sent as a string or number.
    struct FanSpeeds: Equatable, Sendable {
        var part: Int?
        var aux: Int?
        var chamber: Int?

        static let airductFunctions: [Int: ControlFan] = [0: .part, 1: .aux, 2: .chamber]

        init(print: JSONValue?) {
            part = Self.percent(print?["cooling_fan_speed"])
            aux = Self.percent(print?["big_fan1_speed"])
            chamber = Self.percent(print?["big_fan2_speed"])
            if let packed = print?["fan_gear"]?.int, packed >= 0 {
                part = Self.rounded(Double(packed & 0xFF) / 255 * 100)
                aux = Self.rounded(Double((packed >> 8) & 0xFF) / 255 * 100)
                chamber = Self.rounded(Double((packed >> 16) & 0xFF) / 255 * 100)
            }
            for entry in print?["device"]?["airduct"]?["parts"]?.array ?? [] {
                guard let function = entry["func"]?.int, let fan = Self.airductFunctions[function],
                      let state = entry["state"]?.number else { continue }
                let value = Self.rounded(state)
                switch fan {
                case .part: part = value
                case .aux: aux = value
                case .chamber: chamber = value
                }
            }
        }

        /// Gear 0-15 (number or numeric string) to percent.
        static func percent(_ value: JSONValue?) -> Int? {
            guard let gear = value?.number else { return nil }
            return rounded(min(15, max(0, gear)) / 15 * 100)
        }

        private static func rounded(_ percent: Double) -> Int {
            Int((min(100, max(0, percent)) / Double(ControlFan.step)).rounded()) * ControlFan.step
        }

        func percent(for fan: ControlFan) -> Int? {
            switch fan {
            case .part: part
            case .aux: aux
            case .chamber: chamber
            }
        }
    }
}

/// Which controls are usable. Pure, so the matrix is unit-tested.
nonisolated struct ControlAccess: Equatable, Sendable {
    let temperature: Bool
    let fans: Bool
    let speed: Bool
    let motion: Bool
    /// Jogging also needs all axes homed; until then only home is offered.
    let jog: Bool

    init(deviceTrusted: Bool, printerOnline: Bool, jobState: PrinterStatus.JobState, homed: Bool = false,
         filamentChange: Bool = false) {
        let base = deviceTrusted && printerOnline && !filamentChange
        temperature = base
        fans = base
        // Same gates as the bridge: speed only while printing or paused, jog and home only when idle.
        speed = base && (jobState == .running || jobState == .paused)
        motion = base && (jobState == .idle || jobState == .finished || jobState == .failed)
        jog = motion && homed
    }
}
