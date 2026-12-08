import Foundation

/// AMS control actions for POST /api/v1/commands (names and params as in bridge `commands_ams.go`),
/// sent with `BridgeClient.send(_:)`.
nonisolated enum AMSAction {
    nonisolated struct Load: BridgeAction {
        static let action = "ams_load"
        let amsID: Int
        let slotID: Int
        /// Only for external spools (0 right, 1 left); AMS units follow their own attach point.
        var extruder: Int?
        enum CodingKeys: String, CodingKey { case amsID = "ams_id", slotID = "slot_id", extruder }
    }

    nonisolated struct Unload: BridgeAction {
        static let action = "ams_unload"
        let amsID: Int
        var extruder: Int?
        enum CodingKeys: String, CodingKey { case amsID = "ams_id", extruder }
    }

    nonisolated struct DryStart: BridgeAction {
        static let action = "ams_dry_start"
        let amsID: Int
        let filament: String
        let tempC: Int
        let hours: Int
        enum CodingKeys: String, CodingKey { case amsID = "ams_id", filament, tempC = "temp_c", hours }
    }

    nonisolated struct DryStop: BridgeAction {
        static let action = "ams_dry_stop"
        let amsID: Int
        enum CodingKeys: String, CodingKey { case amsID = "ams_id" }
    }
}

nonisolated extension AMSAction.Load {
    /// External spools: 255 feeds the right extruder (0), 254 the left one (1).
    static func extruder(forExternal amsID: Int) -> Int? {
        switch amsID {
        case 255: 0
        case 254: 1
        default: nil
        }
    }
}
