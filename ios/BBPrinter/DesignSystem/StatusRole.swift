import SwiftUI

/// Meaning of a status colour. Colour is never the only carrier: every role has a symbol too.
nonisolated enum StatusRole: Equatable, Sendable, CaseIterable {
    case success, warning, error, info, active, neutral

    var symbol: String {
        switch self {
        case .success: "checkmark.circle.fill"
        case .warning: "exclamationmark.triangle.fill"
        case .error: "xmark.octagon.fill"
        case .info: "info.circle.fill"
        case .active: "play.circle.fill"
        case .neutral: "circle"
        }
    }

    /// Palette for the roles that have a tinted banner/chip look; `nil` for active and neutral.
    var colors: RoleColors? {
        switch self {
        case .success: Palette.success
        case .warning: Palette.warning
        case .error: Palette.error
        case .info: Palette.info
        case .active, .neutral: nil
        }
    }

    init(severity: HMSMessage.Severity) {
        switch severity {
        case .fatal, .serious: self = .error
        case .common, .unknown: self = .warning
        case .info: self = .info
        }
    }

    init(jobState: PrinterStatus.JobState) {
        switch jobState {
        case .running, .preparing: self = .active
        case .paused: self = .warning
        case .failed: self = .error
        case .finished: self = .success
        case .idle, .other: self = .neutral
        }
    }

    // Light/dark is resolved at render time by the dynamic UIColor behind each `ColorPair`.
    var foreground: Color {
        switch self {
        case .active: .accentColor
        case .neutral: .secondary
        default: colors?.foreground.color ?? .secondary
        }
    }

    /// Spoken level prefix for banners; `nil` for roles that are not announced as a level.
    var spokenLevel: String? {
        switch self {
        case .error: String(localized: "Error")
        case .warning: String(localized: "Warning")
        case .info: String(localized: "Info")
        case .success: String(localized: "Success")
        case .active, .neutral: nil
        }
    }

    /// Destructive roles keep the destructive button trait.
    var buttonRole: ButtonRole? { self == .error ? .destructive : nil }

    var tint: Color { colors?.tint.color ?? Palette.cardSurface.color }
    var border: Color { colors?.border.color ?? Color(.separator) }
}

extension HMSMessage.Severity {
    /// Short level name shown on the chip and read by VoiceOver.
    var levelName: String {
        switch self {
        case .fatal: String(localized: "Critical")
        case .serious: String(localized: "Serious")
        case .common: String(localized: "Warning")
        case .info: String(localized: "Information")
        case .unknown: String(localized: "Notice")
        }
    }

    /// Most severe first.
    var rank: Int {
        switch self {
        case .fatal: 0
        case .serious: 1
        case .common: 2
        case .info: 3
        case .unknown: 4
        }
    }
}

/// Heating text is orange, cooling text blue, otherwise primary.
nonisolated enum TemperatureTrend: Equatable, Sendable {
    case neutral, heating, cooling

    /// Hysteresis in degrees C around the target.
    static let tolerance = 2.0
    /// Without a target, only a part clearly above room temperature counts as cooling.
    static let ambient = 40.0

    init(current: Double, target: Double?) {
        guard let target, target > 0 else {
            self = current > Self.ambient ? .cooling : .neutral
            return
        }
        if target > current + Self.tolerance {
            self = .heating
        } else if target < current - Self.tolerance {
            self = .cooling
        } else {
            self = .neutral
        }
    }

    init(_ temperature: PrinterStatus.Temperature?) {
        guard let temperature else { self = .neutral; return }
        self.init(current: temperature.current, target: temperature.target)
    }

    var spoken: String {
        switch self {
        case .neutral: ""
        case .heating: String(localized: "heating up")
        case .cooling: String(localized: "cooling down")
        }
    }

    /// Direction symbol so the trend is not carried by colour alone; `nil` when neutral.
    var symbol: String? {
        switch self {
        case .neutral: nil
        case .heating: "arrow.up"
        case .cooling: "arrow.down"
        }
    }

    var color: Color {
        switch self {
        case .neutral: .primary
        case .heating: Palette.warning.foreground.color
        case .cooling: Palette.info.foreground.color
        }
    }
}

/// Groups an HMS code into blocks of four, e.g. "0500030000020070" -> "0500_0300_0002_0070" (the wiki form).
nonisolated enum HMSCodeFormat {
    static func grouped(_ code: String) -> String {
        let chars = code.filter { $0.isLetter || $0.isNumber }
        guard !chars.isEmpty else { return code }
        return stride(from: 0, to: chars.count, by: 4)
            .map { start in
                let from = chars.index(chars.startIndex, offsetBy: start)
                let to = chars.index(from, offsetBy: 4, limitedBy: chars.endIndex) ?? chars.endIndex
                return String(chars[from..<to])
            }
            .joined(separator: "_")
    }
}
