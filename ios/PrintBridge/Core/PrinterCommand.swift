import Foundation

/// The always-available printer actions.
nonisolated enum CoreAction {
    nonisolated struct Refresh: BridgeAction { static let action = "refresh" }
    nonisolated struct Pause: BridgeAction { static let action = "pause" }
    nonisolated struct Resume: BridgeAction { static let action = "resume" }
    nonisolated struct Stop: BridgeAction { static let action = "stop" }

    nonisolated struct Speed: BridgeAction {
        static let action = "speed"
        let level: Int
    }

    nonisolated struct Light: BridgeAction {
        static let action = "light"
        let node: String
        let on: Bool
    }
}

/// The dashboard's printer controls.
nonisolated enum PrinterCommand: Sendable, Equatable {
    case refresh
    case pause
    case resume
    case stop
    case speed(SpeedLevel)
    case chamberLight(on: Bool)

    enum SpeedLevel: Int, CaseIterable, Sendable, Identifiable {
        case silent = 1, standard, sport, ludicrous
        var id: Int { rawValue }
        var title: String {
            switch self {
            case .silent: String(localized: "Silent")
            case .standard: String(localized: "Standard")
            case .sport: String(localized: "Sport")
            case .ludicrous: String(localized: "Ludicrous")
            }
        }
    }

    var action: any BridgeAction {
        switch self {
        case .refresh: CoreAction.Refresh()
        case .pause: CoreAction.Pause()
        case .resume: CoreAction.Resume()
        case .stop: CoreAction.Stop()
        case .speed(let level): CoreAction.Speed(level: level.rawValue)
        case .chamberLight(let on): CoreAction.Light(node: "chamber_light", on: on)
        }
    }

    func body() throws -> Data {
        try action.body()
    }
}
