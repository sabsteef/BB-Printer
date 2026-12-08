import SwiftUI

/// Spacing scale in points. Use these instead of literals.
nonisolated enum Spacing {
    static let xxs: CGFloat = 2
    static let xs: CGFloat = 4
    static let s: CGFloat = 8
    static let m: CGFloat = 12
    static let l: CGFloat = 16
    static let xl: CGFloat = 24
}

/// Corner radii.
nonisolated enum Radius {
    static let card: CGFloat = 16
    static let tile: CGFloat = 12
    static let banner: CGFloat = 10
    static let chip: CGFloat = 8
}

/// Fixed sizes in points.
nonisolated enum Size {
    /// Minimum touch target (HIG).
    static let touchTarget: CGFloat = 44
    static let spoolGlyph: CGFloat = 44
    /// Default size of the job percentage; scaled with Dynamic Type via `@ScaledMetric`.
    static let heroPercent: CGFloat = 40
}

/// Semantic text styles. All scale with Dynamic Type.
enum Typography {
    static func hero(size: CGFloat) -> Font { .system(size: size, weight: .bold, design: .rounded) }
    static let metric = Font.title2.weight(.semibold)
    static let metricTarget = Font.subheadline
    static let sectionTitle = Font.headline
    static let cardTitle = Font.subheadline.weight(.semibold)
    static let body = Font.subheadline
    static let meta = Font.footnote
    static let chip = Font.caption.weight(.semibold)
    static let tileLabel = Font.caption.weight(.medium)
    static let code = Font.caption.monospaced()
}
