import CoreGraphics
import Foundation

/// Geometry and meaning of the round jog pad: a home button in the centre, an inner ring (1 mm) and an outer ring
/// (10 mm), each split in four quadrants (Y plus on top, Y minus below, X minus left, X plus right).
/// Pure, so hit-testing is unit-tested without a view.
nonisolated enum MotionPadGeometry {
    /// Radii as fractions of the outer radius.
    static let homeFraction: CGFloat = 0.27
    static let splitFraction: CGFloat = 0.63

    enum Ring: Sendable, Hashable {
        case fine, coarse

        var step: Double { self == .fine ? 1 : 10 }
        var innerFraction: CGFloat { self == .fine ? MotionPadGeometry.homeFraction : MotionPadGeometry.splitFraction }
        var outerFraction: CGFloat { self == .fine ? MotionPadGeometry.splitFraction : 1 }
    }

    struct Segment: Hashable, Identifiable, Sendable {
        let axis: JogAxis
        let direction: JogDirection
        let ring: Ring

        var id: String { "\(axis.rawValue)-\(direction.rawValue)-\(Int(ring.step))" }
        var step: Double { ring.step }

        /// Centre angle in degrees, 0 = right, 90 = down (screen coordinates).
        var centerAngle: Double {
            switch (axis, direction) {
            case (.x, .plus): 0
            case (.y, .minus): 90
            case (.x, .minus): 180
            default: 270  // Y plus on top
            }
        }

        /// "Y plus 10 mm", the VoiceOver label.
        var accessibilityLabel: String {
            let name = axis.rawValue.uppercased()
            return direction == .plus ? String(localized: "\(name) plus \(Int(step)) mm") : String(localized: "\(name) minus \(Int(step)) mm")
        }

        /// "Y" or "-X", the short axis label drawn on the segment.
        var axisLabel: String { "\(direction == .plus ? "" : "-")\(axis.rawValue.uppercased())" }
    }

    enum Hit: Equatable, Sendable {
        case home
        case segment(Segment)
    }

    /// All eight segments, outer ring last so it is drawn above nothing it overlaps.
    static let segments: [Segment] = [Ring.fine, .coarse].flatMap { ring in
        [(JogAxis.y, JogDirection.plus), (.x, .plus), (.y, .minus), (.x, .minus)].map {
            Segment(axis: $0.0, direction: $0.1, ring: ring)
        }
    }

    /// Which part of the pad a point touches; nil outside the outer circle.
    static func hit(_ point: CGPoint, center: CGPoint, radius: CGFloat) -> Hit? {
        let dx = point.x - center.x, dy = point.y - center.y
        let distance = (dx * dx + dy * dy).squareRoot()
        guard radius > 0, distance <= radius else { return nil }
        if distance <= radius * homeFraction { return .home }
        let ring: Ring = distance <= radius * splitFraction ? .fine : .coarse
        // Quadrants are split on the diagonals; a point exactly on one belongs to the vertical pair.
        if abs(dy) >= abs(dx) {
            return .segment(Segment(axis: .y, direction: dy <= 0 ? .plus : .minus, ring: ring))
        }
        return .segment(Segment(axis: .x, direction: dx >= 0 ? .plus : .minus, ring: ring))
    }

    /// Mid point of a segment, where its glyph is drawn.
    static func labelPoint(_ segment: Segment, center: CGPoint, radius: CGFloat) -> CGPoint {
        let r = radius * (segment.ring.innerFraction + segment.ring.outerFraction) / 2
        let a = segment.centerAngle * .pi / 180
        return CGPoint(x: center.x + r * CGFloat(cos(a)), y: center.y + r * CGFloat(sin(a)))
    }
}
