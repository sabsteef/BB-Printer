import SwiftUI

/// Text, symbol and colour per print phase. Colour never carries the meaning alone.
extension PrintActivityAttributes.ContentState.Phase {
    var title: String {
        switch self {
        case .printing: String(localized: "Printing")
        case .paused: String(localized: "Paused")
        case .preparing: String(localized: "Preparing")
        case .finished: String(localized: "Finished")
        case .failed: String(localized: "Failed")
        case .error: String(localized: "Error")
        }
    }

    var symbol: String {
        switch self {
        case .printing: "play.fill"
        case .paused: "pause.fill"
        case .preparing: "hourglass"
        case .finished: "checkmark.circle.fill"
        case .failed: "xmark.octagon.fill"
        case .error: "exclamationmark.triangle.fill"
        }
    }

    /// System colours adapt to dark and light; the lock screen supplies the background.
    var tint: Color {
        switch self {
        case .printing, .preparing: .blue
        case .paused: .orange
        case .finished: .green
        case .failed, .error: .red
        }
    }
}

extension PrintActivityAttributes.ContentState {
    var hmsText: String? {
        switch hmsSeverity {
        case .none: nil
        case .warning: String(localized: "Warning")
        case .error: String(localized: "Printer error")
        }
    }

    var hmsTint: Color { hmsSeverity == .error ? .red : .orange }

    var layerText: String? {
        totalLayers > 0 ? String(localized: "Layer \(layer)/\(totalLayers)") : nil
    }

    var nozzleText: String? {
        switch activeNozzle {
        case .left: String(localized: "Left nozzle")
        case .right: String(localized: "Right nozzle")
        case nil: nil
        }
    }

    /// Static remaining time, used when no live timer applies (paused, finished).
    var remainingText: String {
        Duration.seconds(remainingMinutes * 60).formatted(.units(allowed: [.hours, .minutes], width: .narrow))
    }

    var spokenSummary: String {
        var parts = [state.title, String(localized: "\(progress) percent")]
        if state == .printing || state == .paused { parts.append(String(localized: "\(remainingText) remaining")) }
        if let hmsText { parts.append(hmsText) }
        return parts.joined(separator: ", ")
    }
}
