import SwiftUI

/// Teal accent of the motion sheet (own colours, light and dark).
enum MotionPalette {
    static let teal = ColorPair(light: 0x0B7F7B, dark: 0x2DD4BF).color
    static let onTeal = ColorPair(light: 0xFFFFFF, dark: 0x04201E).color
    static let surface = Palette.surface.color
}

/// Round jog pad: home in the centre, 1 mm inner ring, 10 mm outer ring. Every segment is its own button whose tap
/// area is the ring segment, so touches land on exactly what is drawn and VoiceOver gets one element per segment.
struct MotionPadView: View {
    let jogEnabled: Bool
    let homeEnabled: Bool
    let onJog: (MotionPadGeometry.Segment) -> Void
    let onHome: () -> Void
    @State private var taps = 0

    var body: some View {
        GeometryReader { proxy in
            let side = min(proxy.size.width, proxy.size.height)
            let center = CGPoint(x: proxy.size.width / 2, y: proxy.size.height / 2)
            let radius = side / 2
            ZStack {
                ForEach(MotionPadGeometry.segments) { segment in
                    segmentButton(segment, center: center, radius: radius)
                }
                separators(center: center, radius: radius)
                homeButton(center: center, radius: radius)
            }
        }
        .aspectRatio(1, contentMode: .fit)
        .sensoryFeedback(.impact(weight: .light), trigger: taps)
    }

    private func segmentButton(_ segment: MotionPadGeometry.Segment, center: CGPoint, radius: CGFloat) -> some View {
        let shape = AnnularSector(segment: segment)
        return Button {
            taps += 1
            onJog(segment)
        } label: {
            shape.fill(Color.clear)
                .overlay { segmentGlyph(segment).position(MotionPadGeometry.labelPoint(segment, center: center, radius: radius)) }
        }
        .buttonStyle(PadSegmentStyle(shape: shape, ring: segment.ring, enabled: jogEnabled))
        .contentShape(shape)
        .disabled(!jogEnabled)
        .accessibilityLabel(segment.accessibilityLabel)
    }

    @ViewBuilder private func segmentGlyph(_ segment: MotionPadGeometry.Segment) -> some View {
        VStack(spacing: 0) {
            if segment.ring == .coarse {
                Text(segment.axisLabel).font(.callout.weight(.bold))
                Text("10").font(.caption2.weight(.medium)).opacity(0.75)
            } else {
                Image(systemName: Self.chevron(segment)).font(.footnote.weight(.bold))
                Text("1").font(.caption2.weight(.medium)).opacity(0.75)
            }
        }
        .allowsHitTesting(false)
    }

    private static func chevron(_ segment: MotionPadGeometry.Segment) -> String {
        switch (segment.axis, segment.direction) {
        case (.y, .plus): "chevron.up"
        case (.y, .minus): "chevron.down"
        case (.x, .plus): "chevron.right"
        default: "chevron.left"
        }
    }

    /// Thin lines in the card colour: the diagonals between the quadrants and the circles between the rings.
    private func separators(center: CGPoint, radius: CGFloat) -> some View {
        Canvas { ctx, _ in
            let width: CGFloat = 3
            var diagonals = Path()
            for sign in [-1.0, 1.0] {
                let d = radius / 2.0.squareRoot()
                diagonals.move(to: CGPoint(x: center.x - d, y: center.y - sign * d))
                diagonals.addLine(to: CGPoint(x: center.x + d, y: center.y + sign * d))
            }
            ctx.stroke(diagonals, with: .color(MotionPalette.surface), lineWidth: width)
            for fraction in [MotionPadGeometry.homeFraction, MotionPadGeometry.splitFraction] {
                let r = radius * fraction
                ctx.stroke(Path(ellipseIn: CGRect(x: center.x - r, y: center.y - r, width: 2 * r, height: 2 * r)),
                           with: .color(MotionPalette.surface), lineWidth: width)
            }
        }
        .allowsHitTesting(false)
    }

    private func homeButton(center: CGPoint, radius: CGFloat) -> some View {
        let r = radius * MotionPadGeometry.homeFraction - 2
        return Button {
            taps += 1
            onHome()
        } label: {
            Image(systemName: "house.fill").font(.title2)
        }
        .buttonStyle(PadHomeStyle(enabled: homeEnabled))
        .frame(width: 2 * r, height: 2 * r)
        .contentShape(Circle())
        .position(center)
        .disabled(!homeEnabled)
        .accessibilityLabel("Go home")
        .accessibilityHint("Asks first whether the build plate is empty")
    }
}

private struct PadSegmentStyle: ButtonStyle {
    let shape: AnnularSector
    let ring: MotionPadGeometry.Ring
    let enabled: Bool

    func makeBody(configuration: Configuration) -> some View {
        let base: Color = ring == .fine ? Color.primary.opacity(0.08) : Color.primary.opacity(0.035)
        configuration.label
            .foregroundStyle(configuration.isPressed ? MotionPalette.onTeal : Color.primary)
            .background { shape.fill(configuration.isPressed ? MotionPalette.teal : base) }
            .opacity(enabled ? 1 : 0.4)
            .animation(.easeOut(duration: 0.12), value: configuration.isPressed)
    }
}

private struct PadHomeStyle: ButtonStyle {
    let enabled: Bool

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .foregroundStyle(configuration.isPressed ? MotionPalette.onTeal : MotionPalette.teal)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(Circle().fill(configuration.isPressed ? MotionPalette.teal : MotionPalette.teal.opacity(0.16)))
            .overlay(Circle().strokeBorder(MotionPalette.teal.opacity(0.5), lineWidth: 1.5))
            .opacity(enabled ? 1 : 0.4)
            .animation(.easeOut(duration: 0.12), value: configuration.isPressed)
    }
}
