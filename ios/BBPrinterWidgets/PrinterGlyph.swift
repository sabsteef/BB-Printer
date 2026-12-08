import SwiftUI

/// Own small printer drawing: frame, gantry bar with a nozzle, and a print bed. Used in the Dynamic Island.
nonisolated struct PrinterGlyphShape: Shape {
    func path(in rect: CGRect) -> Path {
        var p = Path()
        let w = rect.width, h = rect.height
        // frame
        p.addRoundedRect(in: CGRect(x: rect.minX + w * 0.08, y: rect.minY + h * 0.06, width: w * 0.84, height: h * 0.88),
                         cornerSize: CGSize(width: w * 0.12, height: w * 0.12))
        // gantry bar
        p.move(to: CGPoint(x: rect.minX + w * 0.08, y: rect.minY + h * 0.28))
        p.addLine(to: CGPoint(x: rect.minX + w * 0.92, y: rect.minY + h * 0.28))
        // nozzle
        p.move(to: CGPoint(x: rect.minX + w * 0.40, y: rect.minY + h * 0.28))
        p.addLine(to: CGPoint(x: rect.minX + w * 0.60, y: rect.minY + h * 0.28))
        p.addLine(to: CGPoint(x: rect.midX, y: rect.minY + h * 0.48))
        p.closeSubpath()
        // bed
        p.move(to: CGPoint(x: rect.minX + w * 0.22, y: rect.minY + h * 0.72))
        p.addLine(to: CGPoint(x: rect.minX + w * 0.78, y: rect.minY + h * 0.72))
        return p
    }
}

struct PrinterGlyph: View {
    var body: some View {
        PrinterGlyphShape()
            .stroke(style: StrokeStyle(lineWidth: 1.6, lineCap: .round, lineJoin: .round))
            .aspectRatio(1, contentMode: .fit)
            .accessibilityHidden(true)
    }
}
