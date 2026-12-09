import Foundation

/// Pure label, colour and text logic for the visual AMS component. Unit-tested.
nonisolated enum AMSVisual {
    /// "A", "B"... for regular units; "HT1", "HT2"... for the 128+ ids.
    static func unitLabel(_ unit: AMSStatus.Unit) -> String {
        if unit.id >= 128 { return "HT\(unit.id - 127)" }
        guard (0..<26).contains(unit.id), let scalar = UnicodeScalar(65 + unit.id) else { return "\(unit.id + 1)" }
        return String(Character(scalar))
    }

    static func isHighTemp(_ unit: AMSStatus.Unit) -> Bool { unit.id >= 128 || unit.typeCode == 4 }

    /// "A2" for regular units, "HT1" for the single HT slot.
    static func slotLabel(unit: AMSStatus.Unit, slot: Int) -> String {
        unit.id >= 128 ? unitLabel(unit) : "\(unitLabel(unit))\(slot + 1)"
    }

    static func externalLabel(_ id: Int, count: Int) -> String {
        guard count > 1 else { return String(localized: "External") }
        return id == 255 ? String(localized: "External right") : String(localized: "External left")
    }

    /// Extruder side a unit feeds; right (main) unless it reports left (1).
    static func isLeft(_ unit: AMSStatus.Unit) -> Bool { unit.extruderAttach == 1 }

    /// "A · Left" caption above a unit.
    static func caption(_ unit: AMSStatus.Unit, dual: Bool) -> String {
        dual ? "\(unitLabel(unit)) · \(isLeft(unit) ? String(localized: "Left") : String(localized: "Right"))" : unitLabel(unit)
    }

    /// Humidity pill text: percentage, else the coarse level as a letter A-E.
    static func humidityText(_ unit: AMSStatus.Unit) -> String? {
        if let percent = unit.humidityPercent { return "\(percent)%" }
        guard let level = unit.humidityLevel, (1...5).contains(level) else { return nil }
        return String(Character(UnicodeScalar(64 + level)!))
    }


    /// Mix toward white by `amount` (0...1).
    static func lighter(_ color: RGB, by amount: Double) -> RGB {
        RGB(red: color.red + (1 - color.red) * amount, green: color.green + (1 - color.green) * amount,
            blue: color.blue + (1 - color.blue) * amount)
    }

    /// Tint for the filament image: dark colours are lifted a little so the windings stay visible.
    static func spoolTint(_ color: RGB) -> RGB { color.relativeLuminance < 0.25 ? lighter(color, by: 0.25) : color }

    /// Dark-grey-safe shade of a filament colour (0...1 multiplier), used for the spool rims.
    static func shade(_ color: RGB, by factor: Double) -> RGB {
        RGB(red: min(1, color.red * factor), green: min(1, color.green * factor), blue: min(1, color.blue * factor))
    }

    /// Drying text; only for units that can dry. The report has no heating/cooling phase, so only
    /// "drying" (time left) and "inactive" can be told apart.
    static func dryingText(_ unit: AMSStatus.Unit) -> String? {
        guard DryingLimits(unit: unit).isDryingCapable else { return nil }
        guard let minutes = unit.dryingMinutesLeft else { return String(localized: "Inactive") }
        return String(localized: "Drying · \(duration(minutes)) left")
    }

    static func duration(_ minutes: Int) -> String {
        Duration.seconds(minutes * 60).formatted(.units(allowed: [.hours, .minutes], width: .narrow))
    }

    // MARK: Colour

    enum Fill: Equatable {
        case empty
        case unknown
        case transparent
        case solid(RGB)
    }

    static func fill(for spool: AMSStatus.Spool) -> Fill {
        if spool.isEmpty { return .empty }
        guard let hex = spool.colorHex, hex.count == 6 || hex.count == 8, let value = UInt32(hex.prefix(6), radix: 16) else { return .unknown }
        if hex.count == 8, let alpha = UInt32(hex.suffix(2), radix: 16), alpha < 0x40 { return .transparent }
        return .solid(RGB(hex: value))
    }

    /// Black or white, whichever has the higher WCAG contrast on the colour.
    static func prefersDarkText(on color: RGB) -> Bool {
        color.contrast(with: RGB(hex: 0x000000)) >= color.contrast(with: RGB(hex: 0xFFFFFF))
    }

    /// Light colours (white, cream) vanish on a light card and need a visible border.
    static func needsStrongBorder(_ color: RGB) -> Bool { color.relativeLuminance > 0.6 || color.relativeLuminance < 0.04 }

    /// Localised colour name for VoiceOver ("red").
    static func colorName(_ color: RGB) -> String {
        let maxC = max(color.red, color.green, color.blue), minC = min(color.red, color.green, color.blue)
        let delta = maxC - minC
        let value = maxC, saturation = maxC == 0 ? 0 : delta / maxC
        if value < 0.2 { return String(localized: "black") }
        if saturation < 0.14 { return value > 0.85 ? String(localized: "white") : String(localized: "gray") }
        var hue: Double
        if maxC == color.red { hue = 60 * ((color.green - color.blue) / delta).truncatingRemainder(dividingBy: 6) }
        else if maxC == color.green { hue = 60 * ((color.blue - color.red) / delta + 2) }
        else { hue = 60 * ((color.red - color.green) / delta + 4) }
        if hue < 0 { hue += 360 }
        switch hue {
        case ..<15, 345...: return String(localized: "red")
        case ..<45: return value < 0.65 ? String(localized: "brown") : String(localized: "orange")
        case ..<70: return String(localized: "yellow")
        case ..<165: return String(localized: "green")
        case ..<200: return String(localized: "turquoise")
        case ..<255: return String(localized: "blue")
        case ..<290: return String(localized: "purple")
        default: return String(localized: "pink")
        }
    }

    /// "Slot A2, PLA, red, 80 percent left, active".
    static func accessibilityLabel(name: String, spool: AMSStatus.Spool, isActive: Bool) -> String {
        guard let material = FilamentName.full(spool) else { return "\(name), \(String(localized: "empty"))" }
        var parts = [name, material]
        switch fill(for: spool) {
        case .solid(let rgb): parts.append(colorName(rgb))
        case .transparent: parts.append(String(localized: "transparent"))
        default: parts.append(String(localized: "color unknown"))
        }
        if let remain = spool.remainPercent {
            parts.append(String(localized: "\(remain) percent left"))
            parts.append(String(localized: "read by the printer"))
        } else {
            parts.append(String(localized: "set by hand"))
        }
        if isActive { parts.append(String(localized: "active")) }
        return parts.joined(separator: ", ")
    }
}
