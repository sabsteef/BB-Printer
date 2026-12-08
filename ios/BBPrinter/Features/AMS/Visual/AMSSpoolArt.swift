import SwiftUI

/// Fixed colours of the illustration panel. The panel is dark in both appearances on purpose.
nonisolated enum AMSScenePalette {
    static func color(_ hex: UInt32) -> Color { Color(RGB(hex: hex).uiColor) }
    static let surface = color(0x16191D)
    static let housing = color(0x262B32)
    static let pill = color(0x20252B)
    static let hub = color(0x0E1115)
    static let line = color(0x5A626C)
    static let text = color(0xD7DBE0)
    static let muted = color(0x8A929C)
    static let dim = color(0x646C76)
    static let teal = color(0x2DD4BF)
    static let drop = color(0x60A5FA)
    /// Drying sun.
    static let heat = color(0xFF5A3C)
    static let chipSelected = color(0x3A4048)
}

/// One spool, seen from the front of the unit: the spool frame (flanges and hub) with the filament wound between
/// the flanges in its own colour. Unknown colour is grey with stripes and a "?"; an empty slot draws nothing.
struct AMSSpoolArt: View {
    let spool: AMSStatus.Spool
    var isActive = false
    /// Slot width / spool width: leaves clear space between neighbouring spools.
    var gapFactor: CGFloat = AMSSceneLayout.spoolFill

    /// Size of the SpoolFrame image, and where the filament sits in it (fractions of that size).
    static let frameSize = CGSize(width: 370, height: 851)
    private static let filamentWidth: CGFloat = 0.78, filamentHeight: CGFloat = 0.952

    var body: some View {
        GeometryReader { geo in
            let h = min(geo.size.height, geo.size.width / (AMSSceneLayout.spoolAspect * gapFactor))
            let w = h * AMSSceneLayout.spoolAspect
            ZStack {
                if !spool.isEmpty {
                    Image("SpoolFrame").resizable().frame(width: w, height: h)
                    filament.frame(width: w * Self.filamentWidth, height: h * Self.filamentHeight)
                    if isActive {
                        RoundedRectangle(cornerRadius: 6).strokeBorder(AMSScenePalette.teal, lineWidth: 2.5)
                            .frame(width: w + 6, height: h + 6)
                    }
                }
            }
            .frame(width: geo.size.width, height: geo.size.height)
        }
    }

    @ViewBuilder private var filament: some View {
        let image = Image("SpoolFilament").resizable()
        switch AMSVisual.fill(for: spool) {
        case .solid(let color):
            image.colorMultiply(Color(AMSVisual.spoolTint(color).uiColor))
        case .transparent:
            image.colorMultiply(Color(red: 0.62, green: 0.82, blue: 0.9)).opacity(0.6)
        case .unknown, .empty:
            image.colorMultiply(AMSScenePalette.color(0x6B727B))
                .overlay {
                    HatchShape(spacing: 7).stroke(Color.white.opacity(0.22), lineWidth: 2)
                        .mask { image }
                }
                .overlay { Text(verbatim: "?").font(.caption.weight(.bold)).foregroundStyle(.white) }
        }
    }
}

/// Diagonal stripes for unknown filament.
nonisolated struct HatchShape: Shape {
    var spacing: CGFloat = 6
    func path(in rect: CGRect) -> Path {
        var p = Path()
        var x = rect.minX - rect.height
        while x < rect.maxX {
            p.move(to: CGPoint(x: x, y: rect.maxY))
            p.addLine(to: CGPoint(x: x + rect.height, y: rect.minY))
            x += spacing
        }
        return p
    }
}
