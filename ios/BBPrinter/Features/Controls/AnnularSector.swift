import SwiftUI

/// Ring segment between two radii (fractions of the outer radius) and two angles in degrees (0 = right, clockwise on
/// screen). The same shape draws a pad segment and defines its tap area.
nonisolated struct AnnularSector: Shape {
    let innerFraction: CGFloat
    let outerFraction: CGFloat
    let startDegrees: Double
    let endDegrees: Double

    init(segment: MotionPadGeometry.Segment) {
        innerFraction = segment.ring.innerFraction
        outerFraction = segment.ring.outerFraction
        startDegrees = segment.centerAngle - 45
        endDegrees = segment.centerAngle + 45
    }

    func path(in rect: CGRect) -> Path {
        let center = CGPoint(x: rect.midX, y: rect.midY)
        let radius = min(rect.width, rect.height) / 2
        var path = Path()
        // SwiftUI's `clockwise` flag is mirrored on screen: false sweeps clockwise as seen.
        path.addArc(center: center, radius: radius * outerFraction, startAngle: .degrees(startDegrees),
                    endAngle: .degrees(endDegrees), clockwise: false)
        path.addArc(center: center, radius: radius * innerFraction, startAngle: .degrees(endDegrees),
                    endAngle: .degrees(startDegrees), clockwise: true)
        path.closeSubpath()
        return path
    }
}
