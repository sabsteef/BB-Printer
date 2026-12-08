import SwiftUI

/// What glows on the drawing. Decided from the report, so it can be tested.
nonisolated struct IllustrationState: Equatable, Sendable {
    /// One flag per nozzle, by extruder id: 0 right, 1 left.
    var hotNozzles: Set<Int> = []
    var bedHot = false
    var lightOn = false

    /// A part counts as hot when it has a target or is clearly above room temperature.
    static let hotThreshold = 50.0

    init(hotNozzles: Set<Int> = [], bedHot: Bool = false, lightOn: Bool = false) {
        self.hotNozzles = hotNozzles
        self.bedHot = bedHot
        self.lightOn = lightOn
    }

    init(status: PrinterStatus?) {
        guard let status else { return }
        hotNozzles = Set(status.extruders.filter { Self.isHot($0.temperature) }.map(\.id))
        bedHot = status.bed.map(Self.isHot) ?? false
        lightOn = status.chamberLightOn ?? false
    }

    static func isHot(_ t: PrinterStatus.Temperature) -> Bool {
        t.target != nil || t.current >= hotThreshold
    }

    var spoken: String {
        var parts = [String(localized: "Drawing of the printer")]
        if !hotNozzles.isEmpty { parts.append(hotNozzles.count > 1 ? String(localized: "both nozzles hot") : String(localized: "nozzle hot")) }
        if bedHot { parts.append(String(localized: "bed hot")) }
        if lightOn { parts.append(String(localized: "light on")) }
        return parts.joined(separator: ", ")
    }
}

/// The printer artwork (`PrinterArt`, the project's own drawing of an enclosed printer) with heat and chamber light
/// shown as soft glows on top. Glow positions are fractions of the artwork, so they scale with it.
struct PrinterIllustration: View {
    let state: IllustrationState

    private let heat = Color(red: 0.95, green: 0.48, blue: 0.15)
    private let light = Color(red: 1.0, green: 0.84, blue: 0.04)
    /// Width / height of the PrinterArt asset (557 x 597).
    private static let aspect: CGFloat = 557.0 / 597.0

    var body: some View {
        GeometryReader { proxy in
            let h = min(proxy.size.height, proxy.size.width / Self.aspect), w = h * Self.aspect
            ZStack(alignment: .topLeading) {
                Image("PrinterArt").resizable().interpolation(.high).frame(width: w, height: h)
                // Chamber light: warm wash over the front glass.
                RoundedRectangle(cornerRadius: w * 0.02)
                    .fill(light.opacity(state.lightOn ? 0.16 : 0))
                    .frame(width: w * 0.56, height: h * 0.52)
                    .offset(x: w * 0.08, y: h * 0.31)
                    .blendMode(.screen)
                // Toolhead glow when a nozzle is hot.
                Circle().fill(heat.opacity(state.hotNozzles.isEmpty ? 0 : 0.55))
                    .frame(width: w * 0.07, height: w * 0.07)
                    .blur(radius: w * 0.02)
                    .offset(x: w * 0.40, y: h * 0.43)
                // Heated bed glow.
                Capsule().fill(heat.opacity(state.bedHot ? 0.6 : 0))
                    .frame(width: w * 0.46, height: h * 0.02)
                    .blur(radius: h * 0.012)
                    .offset(x: w * 0.10, y: h * 0.66)
            }
            .frame(width: w, height: h)
            .frame(width: proxy.size.width, height: proxy.size.height)
            .animation(.easeInOut(duration: 0.3), value: state)
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(state.spoken)
    }
}
