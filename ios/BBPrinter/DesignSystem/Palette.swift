import SwiftUI
import UIKit

/// sRGB colour from a 0xRRGGBB literal, with WCAG contrast maths.
nonisolated struct RGB: Equatable, Sendable {
    let red: Double
    let green: Double
    let blue: Double

    init(red: Double, green: Double, blue: Double) {
        self.red = red; self.green = green; self.blue = blue
    }

    init(hex: UInt32) {
        red = Double((hex >> 16) & 0xFF) / 255
        green = Double((hex >> 8) & 0xFF) / 255
        blue = Double(hex & 0xFF) / 255
    }

    var relativeLuminance: Double {
        func linear(_ c: Double) -> Double { c <= 0.03928 ? c / 12.92 : pow((c + 0.055) / 1.055, 2.4) }
        return 0.2126 * linear(red) + 0.7152 * linear(green) + 0.0722 * linear(blue)
    }

    /// WCAG 2.x contrast ratio, 1...21.
    func contrast(with other: RGB) -> Double {
        let a = relativeLuminance, b = other.relativeLuminance
        return (max(a, b) + 0.05) / (min(a, b) + 0.05)
    }

    var uiColor: UIColor { UIColor(red: red, green: green, blue: blue, alpha: 1) }
}

/// A light and a dark variant of one colour.
nonisolated struct ColorPair: Equatable, Sendable {
    let light: RGB
    let dark: RGB

    init(light: UInt32, dark: UInt32) {
        self.light = RGB(hex: light)
        self.dark = RGB(hex: dark)
    }

    func rgb(dark isDark: Bool) -> RGB { isDark ? dark : light }

    var color: Color {
        let (light, dark) = (light.uiColor, dark.uiColor)
        return Color(UIColor { $0.userInterfaceStyle == .dark ? dark : light })
    }
}

/// Foreground, tinted background and border of one status role.
nonisolated struct RoleColors: Equatable, Sendable {
    let foreground: ColorPair
    let tint: ColorPair
    let border: ColorPair
}

/// Own palette; hues follow the role conventions (green ok, orange warn, red error, blue info).
/// Foregrounds are tuned to pass 4.5:1 as text on both card surfaces and their own tint.
nonisolated enum Palette {
    static let success = RoleColors(
        foreground: ColorPair(light: 0x1B7F37, dark: 0x4CC36B),
        tint: ColorPair(light: 0xE9FAED, dark: 0x0F2A17),
        border: ColorPair(light: 0xD3F8D3, dark: 0x1B4A2A))
    static let warning = RoleColors(
        foreground: ColorPair(light: 0xA85008, dark: 0xF59551),
        tint: ColorPair(light: 0xFFF4EC, dark: 0x331906),
        border: ColorPair(light: 0xFFE9D9, dark: 0x5B2D0C))
    static let error = RoleColors(
        foreground: ColorPair(light: 0xC62828, dark: 0xFF7A7A),
        tint: ColorPair(light: 0xFFEEEE, dark: 0x351414),
        border: ColorPair(light: 0xFFE1E1, dark: 0x5E1414))
    static let info = RoleColors(
        foreground: ColorPair(light: 0x1D60CC, dark: 0x6AA5FF),
        tint: ColorPair(light: 0xF0F6FF, dark: 0x0E1E39),
        border: ColorPair(light: 0xE1ECFF, dark: 0x164899))

    /// Fill of every card, tile and neutral banner (matches iOS secondary system background).
    static let cardSurface = ColorPair(light: 0xF2F2F7, dark: 0x1C1C1E)
    /// Lit chamber-light icon; a dark amber in light mode so it holds 4.5:1 on `cardSurface`.
    static let lightOn = ColorPair(light: 0x7A5C00, dark: 0xFFD60A)
}
