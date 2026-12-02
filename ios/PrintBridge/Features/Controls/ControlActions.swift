import Foundation

/// Bridge actions of the device controls. The client only names an enum and a number; the bridge builds
/// every printer payload itself (never G-code from the app).
nonisolated enum ControlAction {
    nonisolated struct NozzleTemp: BridgeAction {
        static let action = "nozzle_temp"
        let extruder: Int
        let temp: Int
    }

    nonisolated struct BedTemp: BridgeAction {
        static let action = "bed_temp"
        let temp: Int
    }

    nonisolated struct ChamberTemp: BridgeAction {
        static let action = "chamber_temp"
        let temp: Int
    }

    nonisolated struct Fan: BridgeAction {
        static let action = "fan"
        let fan: String
        let percent: Int
    }

    nonisolated struct Jog: BridgeAction {
        static let action = "jog"
        let axis: String
        let dir: String
        let step: Double
        /// Only sent (true) for the 10 mm bed-up move; nil is omitted from the JSON.
        var plateClear: Bool?
        enum CodingKeys: String, CodingKey { case axis, dir, step, plateClear = "plate_clear" }
    }

    /// `plateClear` is the operator's confirmation that the plate is empty; the bridge refuses homing without it.
    nonisolated struct Home: BridgeAction {
        static let action = "home"
        let plateClear: Bool
        enum CodingKeys: String, CodingKey { case plateClear = "plate_clear" }
    }
}

/// What the bridge adds to an accepted command.
nonisolated struct CommandReply: Decodable, Sendable, Equatable {
    var warnings: [String]?

    static var warningTexts: [String: String] {
        ["temperature_change_during_print": String(localized: "Print in progress: a temperature change can affect the result.")]
    }

    var warningText: String? {
        let texts = (warnings ?? []).map { Self.warningTexts[$0] ?? $0 }
        return texts.isEmpty ? nil : texts.joined(separator: " ")
    }
}

nonisolated extension BridgeClient {
    /// Sends a control action and reads the bridge's warnings from the reply.
    func sendControl(_ action: some BridgeAction) async throws -> CommandReply {
        let body = try await send(json: action.envelope, to: "api/v1/commands")
        return (try? JSONDecoder().decode(CommandReply.self, from: body)) ?? CommandReply()
    }
}

nonisolated extension ControlAction {
    /// Manual extrude of a fixed 10 mm; the bridge builds the line and checks nozzle, temperature and state.
    struct Extrude: BridgeAction {
        static let action = "extrude"
        let extruder: Int
        let dir: String

        init(extruder: Int, direction: ExtrudeDirection) {
            self.extruder = extruder
            dir = direction.rawValue
        }
    }
}
