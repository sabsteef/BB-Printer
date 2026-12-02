import SwiftUI

/// Original glyphs for concepts SF Symbols lack. Drawn with plain shapes; sized by the
/// surrounding font so they follow Dynamic Type.

/// One nozzle: heater block on top, tapering tip below.
nonisolated struct NozzleShape: Shape {
    func path(in rect: CGRect) -> Path {
        var p = Path()
        let w = rect.width, h = rect.height
        p.addRoundedRect(in: CGRect(x: rect.minX + w * 0.15, y: rect.minY, width: w * 0.7, height: h * 0.5),
                         cornerSize: CGSize(width: w * 0.12, height: w * 0.12))
        p.move(to: CGPoint(x: rect.minX + w * 0.28, y: rect.minY + h * 0.58))
        p.addLine(to: CGPoint(x: rect.minX + w * 0.72, y: rect.minY + h * 0.58))
        p.addLine(to: CGPoint(x: rect.midX + w * 0.07, y: rect.maxY))
        p.addLine(to: CGPoint(x: rect.midX - w * 0.07, y: rect.maxY))
        p.closeSubpath()
        return p
    }
}

/// Single nozzle glyph, or two side by side with one marked active (`active` 0 = right, 1 = left,
/// matching the printer's extruder ids; the right nozzle is drawn on the right).
struct NozzleGlyph: View {
    enum Layout: Equatable { case single, dual(activeID: Int?) }
    var layout: Layout = .single
    @ScaledMetric(relativeTo: .footnote) private var size = 14

    var body: some View {
        Group {
            switch layout {
            case .single:
                NozzleShape().fill(.foreground).frame(width: size, height: size)
            case .dual(let activeID):
                HStack(spacing: size * 0.1) {
                    nozzle(filled: activeID == 1)
                    nozzle(filled: activeID == 0)
                }
            }
        }
        .accessibilityHidden(true)
    }

    private func nozzle(filled: Bool) -> some View {
        ZStack {
            NozzleShape().stroke(.foreground, lineWidth: 1)
            if filled { NozzleShape().fill(.foreground) }
        }
        .frame(width: size * 0.75, height: size)
    }
}

/// Filament spool seen from the side of the AMS slot: coloured reel with a hub hole.
struct SpoolSlotGlyph: View {
    let color: Color?
    var isEmpty = false
    var isActive = false

    var body: some View {
        ZStack {
            Circle().fill(isEmpty ? AnyShapeStyle(.clear) : AnyShapeStyle(color ?? .gray))
            Circle().strokeBorder(isEmpty ? Color.secondary.opacity(0.5) : Color.primary.opacity(0.15),
                                  style: StrokeStyle(lineWidth: 1.5, dash: isEmpty ? [4, 3] : []))
            if !isEmpty {
                Circle().fill(Color(.secondarySystemBackground)).scaleEffect(0.3)
                Circle().strokeBorder(Color.primary.opacity(0.15), lineWidth: 1).scaleEffect(0.3)
            }
            if isActive {
                Circle().strokeBorder(.tint, lineWidth: 3).padding(-5)
            }
        }
        .accessibilityHidden(true)
    }
}
