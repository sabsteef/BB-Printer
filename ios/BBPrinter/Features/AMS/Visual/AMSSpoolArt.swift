import SwiftUI

/// Fixed colours of the illustration panel. The panel is dark in both appearances on purpose.
nonisolated enum AMSScenePalette {
    static func color(_ hex: UInt32) -> Color { Color(RGB(hex: hex).uiColor) }
    static let surface = color(0x16191D)
    static let housing = color(0x262B32)
    static let base = color(0x1C2025)
    static let pill = color(0x20252B)
    static let hub = color(0x0E1115)
    static let line = color(0x5A626C)
    static let text = color(0xD7DBE0)
    static let muted = color(0x8A929C)
    static let dim = color(0x646C76)
    static let teal = color(0x2DD4BF)
    static let amber = color(0xFBBF24)
    static let drop = color(0x60A5FA)
}

/// One spool, axis horizontal, seen from the front-right. Drawn in a 78 x 150 reference box and scaled:
/// back flange (left), straight rectangular body with vertical arc windings, front flange (right)
/// with rim, face, openings and hub. Empty = same silhouette dashed. Small sizes drop windings/openings.
struct AMSSpoolArt: View {
    let spool: AMSStatus.Spool
    var isActive = false
    /// Slot width / spool width: leaves clear space between neighbouring spools.
    var gapFactor: CGFloat = 1.2

    private static let box = CGSize(width: 78, height: 150)
    private static let cy: CGFloat = 75
    private static let backX: CGFloat = 17, frontX: CGFloat = 61
    private static let bodyHalf: CGFloat = 60
    private static let bodyRect = CGRect(x: backX, y: cy - bodyHalf, width: frontX - backX, height: bodyHalf * 2)

    private static func ellipse(cx: CGFloat, rx: CGFloat, ry: CGFloat, dy: CGFloat = 0) -> Path {
        Path(ellipseIn: CGRect(x: cx - rx, y: cy + dy - ry, width: rx * 2, height: ry * 2))
    }

    /// Right half of an ellipse (rx 12, ry = body half height) starting at x: one winding.
    private static func winding(at x: CGFloat) -> Path {
        let k: CGFloat = 0.5523, rx: CGFloat = 12, ry = bodyHalf
        var p = Path()
        p.move(to: CGPoint(x: x, y: cy - ry))
        p.addCurve(to: CGPoint(x: x + rx, y: cy), control1: CGPoint(x: x + rx * k, y: cy - ry), control2: CGPoint(x: x + rx, y: cy - ry * k))
        p.addCurve(to: CGPoint(x: x, y: cy + ry), control1: CGPoint(x: x + rx, y: cy + ry * k), control2: CGPoint(x: x + rx * k, y: cy + ry))
        return p
    }

    /// Aspect of the SpoolArt image (140 x 192).
    private static let imageAspect: CGFloat = 140.0 / 192.0

    var body: some View {
        switch AMSVisual.fill(for: spool) {
        case .solid(let color): tintedImage(AMSVisual.spoolTint(color))
        case .transparent: tintedImage(RGB(red: 0.62, green: 0.82, blue: 0.9)).opacity(0.6)
        case .empty, .unknown: drawnBody
        }
    }

    /// Greyscale spool image multiplied with the filament colour.
    private func tintedImage(_ tint: RGB) -> some View {
        GeometryReader { geo in
            let h = min(geo.size.height, geo.size.width / (Self.imageAspect * AMSSceneLayout.spoolFill)), w = h * Self.imageAspect
            ZStack {
                Image("SpoolArt").resizable().aspectRatio(Self.imageAspect, contentMode: .fit)
                    .colorMultiply(Color(tint.uiColor))
                    .frame(width: w, height: h)
                if isActive {
                    RoundedRectangle(cornerRadius: 6).strokeBorder(AMSScenePalette.teal, lineWidth: 2.5)
                        .frame(width: w + 6, height: h + 6)
                }
            }
            .frame(width: geo.size.width, height: geo.size.height)
        }
    }

    /// Empty (dashed outline) and unknown colour (hatched "?") keep the drawn spool.
    private var drawnBody: some View {
        let fill = AMSVisual.fill(for: spool)
        return GeometryReader { geo in
            let s = min(geo.size.height / Self.box.height, geo.size.width / (Self.box.width * gapFactor))
            let origin = CGPoint(x: (geo.size.width - Self.box.width * s) / 2, y: (geo.size.height - Self.box.height * s) / 2)
            ZStack {
                Canvas { ctx, _ in
                    ctx.translateBy(x: origin.x, y: origin.y)
                    ctx.scaleBy(x: s, y: s)
                    if spool.isEmpty { drawEmpty(&ctx, s: s) } else { drawFilled(&ctx, fill: fill, s: s) }
                    if isActive {
                        let ring = Path(roundedRect: CGRect(x: -5, y: -4, width: Self.box.width + 10, height: Self.box.height + 8), cornerRadius: 10)
                        ctx.stroke(ring, with: .color(AMSScenePalette.teal), lineWidth: 2.5 / s)
                    }
                }
                if case .unknown = fill {
                    Text("?").font(.caption.weight(.bold)).foregroundStyle(.white)
                        .position(x: origin.x + 39 * s, y: origin.y + Self.cy * s)
                }
            }
        }
    }

    private func drawEmpty(_ ctx: inout GraphicsContext, s: CGFloat) {
        let style = StrokeStyle(lineWidth: 1.2 / s, dash: [5, 4])
        let color = GraphicsContext.Shading.color(AMSScenePalette.dim)
        ctx.stroke(Self.ellipse(cx: Self.backX, rx: 16, ry: 74), with: color, style: style)
        var lines = Path()
        for y in [Self.bodyRect.minY, Self.bodyRect.maxY] {
            lines.move(to: CGPoint(x: Self.backX, y: y)); lines.addLine(to: CGPoint(x: Self.frontX, y: y))
        }
        ctx.stroke(lines, with: color, style: style)
        ctx.stroke(Self.ellipse(cx: Self.frontX, rx: 17, ry: 75), with: color, style: style)
    }

    private func drawFilled(_ ctx: inout GraphicsContext, fill: AMSVisual.Fill, s: CGFloat) {
        let detailed = Self.box.height * s >= 60
        let hair = 1 / s
        let rect = Self.bodyRect
        let rgb: RGB? = { if case .solid(let c) = fill { return c } else { return nil } }()
        // 1. Back flange
        ctx.fill(Self.ellipse(cx: Self.backX, rx: 16, ry: 74), with: .linearGradient(
            Gradient(colors: [AMSScenePalette.color(0x4A525C), AMSScenePalette.color(0x2A3038)]),
            startPoint: CGPoint(x: 0, y: 1), endPoint: CGPoint(x: 0, y: 149)))
        // 2. Body
        let body = Path(rect)
        switch fill {
        case .solid(let c): ctx.fill(body, with: .color(Color(c.uiColor)))
        case .transparent: ctx.fill(body, with: .color(Color(red: 0.62, green: 0.82, blue: 0.9).opacity(0.35)))
        default: ctx.fill(body, with: .color(AMSScenePalette.color(0x3B424B)))
        }
        ctx.drawLayer { layer in
            layer.clip(to: body)
            if case .unknown = fill {
                layer.stroke(HatchShape(spacing: 8).path(in: rect), with: .color(.white.opacity(0.18)), lineWidth: 2)
            }
            // 3. Windings
            if detailed {
                var lines = Path()
                var x = rect.minX
                while x < rect.maxX { lines.addPath(Self.winding(at: x)); x += 6 }
                layer.stroke(lines, with: .color(.black.opacity(0.10 + 0.35 * (rgb?.relativeLuminance ?? 0.3))), lineWidth: hair * 1.2)
            }
            // 4. Cylinder shading
            layer.fill(body, with: .linearGradient(
                Gradient(stops: [.init(color: .black.opacity(0.45), location: 0), .init(color: .white.opacity(0.08), location: 0.22),
                                 .init(color: .white.opacity(0.40), location: 0.34), .init(color: .white.opacity(0.04), location: 0.46),
                                 .init(color: .black.opacity(0.22), location: 0.80), .init(color: .black.opacity(0.55), location: 1)]),
                startPoint: CGPoint(x: 0, y: rect.minY), endPoint: CGPoint(x: 0, y: rect.maxY)))
        }
        if case .transparent = fill {
            ctx.stroke(body, with: .color(.white.opacity(0.55)), lineWidth: hair * 1.5)
        } else if let rgb {
            ctx.stroke(body, with: .color(.white.opacity(AMSVisual.needsStrongBorder(rgb) ? 0.5 : 0.12)), lineWidth: hair)
        }
        // 5. Front flange
        ctx.fill(Self.ellipse(cx: Self.frontX, rx: 17, ry: 75), with: .color(AMSScenePalette.color(0x262C33)))
        ctx.fill(Self.ellipse(cx: Self.frontX, rx: 15, ry: 71), with: .linearGradient(
            Gradient(colors: [AMSScenePalette.color(0x8A939D), AMSScenePalette.color(0x4C545D)]),
            startPoint: CGPoint(x: Self.frontX - 15, y: Self.cy - 71), endPoint: CGPoint(x: Self.frontX + 15, y: Self.cy + 71)))
        if detailed {
            ctx.stroke(Self.ellipse(cx: Self.frontX, rx: 11, ry: 54), with: .color(.black.opacity(0.18)), lineWidth: hair * 1.5)
            for dy in [-38.0, 38.0] { ctx.fill(Self.ellipse(cx: Self.frontX, rx: 4, ry: 7, dy: dy), with: .color(AMSScenePalette.hub)) }
        }
        let hub = Self.ellipse(cx: Self.frontX, rx: 6, ry: 22)
        ctx.fill(hub, with: .color(AMSScenePalette.hub))
        ctx.stroke(hub, with: .color(AMSScenePalette.color(0x9AA3AD)), lineWidth: hair)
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
