import Foundation

/// The build plate the printer detects (`device.plate.cur_id`). The codes are not documented; each one here was
/// matched by hand with the plate on the printer (see the plate change lines in the bridge log).
nonisolated enum BuildPlate: Equatable, Sendable {
    case known(String)
    case unknown(code: String)

    /// Codes confirmed on a real H2D.
    private static let names: [String: String] = [
        "P0301": "Cool Plate SuperTack",
    ]

    /// nil when the printer reports no plate.
    init?(code: String?) {
        guard let code = code?.trimmingCharacters(in: .whitespaces), !code.isEmpty else { return nil }
        self = Self.names[code].map(BuildPlate.known) ?? .unknown(code: code)
    }

    var title: String {
        switch self {
        case .known(let name): name
        case .unknown(let code): String(localized: "Unknown plate (\(code))")
        }
    }
}
