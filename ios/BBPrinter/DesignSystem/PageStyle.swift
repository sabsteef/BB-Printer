import SwiftUI

/// Surfaces and accent of the Devices screens: light-grey page, white cards, own teal accent.
extension Palette {
    static let accent = ColorPair(light: 0x0B7F7B, dark: 0x2DD4BF)
    static let onAccent = ColorPair(light: 0xFFFFFF, dark: 0x04201E)
    static let accentTint = ColorPair(light: 0xE3F4F3, dark: 0x0F2E2C)
    static let page = ColorPair(light: 0xF4F4F4, dark: 0x000000)
    static let surface = ColorPair(light: 0xFFFFFF, dark: 0x1C1C1E)
    static let fill = ColorPair(light: 0xF2F2F2, dark: 0x2C2C2E)
    /// Heating / cooling number colours (text contrast tuned like `Palette.warning`).
    static let heating = ColorPair(light: 0xC2570C, dark: 0xF59551)
    static let cooling = ColorPair(light: 0x1D60CC, dark: 0x6AA5FF)
}

extension View {
    /// White card, radius 12.
    func pageCard(radius: CGFloat = Radius.tile) -> some View {
        background(Palette.surface.color, in: .rect(cornerRadius: radius))
    }

    func pageStyle() -> some View {
        background(Palette.page.color.ignoresSafeArea())
    }
}

/// Section title with an optional "More ›" link on the right.
struct SectionHeader: View {
    /// Titles are catalog keys: literals passed through `String` parameters are looked up when drawn.
    let title: String
    var moreTitle: String?
    var onMore: (() -> Void)?

    var body: some View {
        HStack {
            Text(LocalizedStringKey(title)).font(.headline).accessibilityAddTraits(.isHeader)
            Spacer()
            if let moreTitle, let onMore {
                Button(action: onMore) {
                    HStack(spacing: 2) { Text(LocalizedStringKey(moreTitle)); Image(systemName: "chevron.right").imageScale(.small) }
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                        .frame(minHeight: Size.touchTarget)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("\(title.localizedKey), \(moreTitle.localizedKey)")
            }
        }
    }
}

/// Centred title with a close button on the right, at the top of a bottom sheet.
struct SheetHeader: View {
    let title: String
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        ZStack {
            Text(LocalizedStringKey(title)).font(.headline).accessibilityAddTraits(.isHeader)
            HStack {
                Spacer()
                Button { dismiss() } label: {
                    Image(systemName: "xmark").font(.body.weight(.semibold)).foregroundStyle(.primary)
                        .frame(width: Size.touchTarget, height: Size.touchTarget)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Close")
            }
        }
        .frame(minHeight: Size.touchTarget)
        .padding(.horizontal, Spacing.s)
        .padding(.top, Spacing.xs)
    }
}

/// Big number with a small "/target°C" next to it. Colour follows the trend (heating orange, cooling blue).
struct TempReadout: View {
    let temperature: PrinterStatus.Temperature?
    var numberFont: Font = .title2.weight(.bold)
    var stacked = false

    private var trend: TemperatureTrend { TemperatureTrend(temperature) }
    private var targetText: String { "/\(Int((temperature?.target ?? 0).rounded()))°C" }

    var body: some View {
        let layout = stacked ? AnyLayout(VStackLayout(spacing: 0)) : AnyLayout(HStackLayout(alignment: .firstTextBaseline, spacing: 3))
        layout {
            HStack(spacing: 2) {
                Text(temperature.map { "\(Int($0.current.rounded()))" } ?? "–")
                    .font(numberFont).monospacedDigit()
                    .foregroundStyle(trend.color)
                if let symbol = trend.symbol {
                    Image(systemName: symbol).font(.caption.weight(.bold)).foregroundStyle(trend.color).accessibilityHidden(true)
                }
            }
            Text(targetText).font(.caption).foregroundStyle(.secondary).monospacedDigit()
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(spoken)
    }

    private var spoken: String {
        guard let temperature else { return String(localized: "unknown") }
        var parts = [String(localized: "\(Int(temperature.current.rounded())) degrees")]
        if let target = temperature.target, target > 0 { parts.append(String(localized: "target \(Int(target.rounded()))")) }
        if !trend.spoken.isEmpty { parts.append(trend.spoken) }
        return parts.joined(separator: ", ")
    }
}

/// Control tile of the Device Control grid: label top-left, chevron top-right, value (or toggle) bottom.
struct ControlTile<Value: View>: View {
    let title: String
    var showsChevron = true
    var height: CGFloat = 72
    @ViewBuilder var value: Value

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack {
                Text(LocalizedStringKey(title)).font(.footnote).foregroundStyle(.secondary).lineLimit(1)
                Spacer(minLength: Spacing.xs)
                if showsChevron {
                    Image(systemName: "chevron.right").font(.caption.weight(.semibold)).foregroundStyle(.secondary)
                        .accessibilityHidden(true)
                }
            }
            Spacer(minLength: Spacing.xs)
            value
        }
        .padding(Spacing.l)
        .frame(maxWidth: .infinity, minHeight: height, alignment: .topLeading)
        .pageCard()
        .contentShape(.rect(cornerRadius: Radius.tile))
    }
}

/// Tile value text: 17 semibold.
struct TileValue: View {
    let text: String
    var body: some View { Text(text).font(.body.weight(.semibold)).lineLimit(1).minimumScaleFactor(0.8) }
}

/// Our own extruder drawing: toolhead with fan duct, filament lines and tip. Plain shapes, no vendor art.
struct ExtruderDrawing: View {
    var active = true
    var hot = false

    /// Width / height of the ExtruderArt asset (510 x 684): the project's own toolhead drawing, label left blank.
    private static let aspect: CGFloat = 510.0 / 684.0

    var body: some View {
        GeometryReader { geo in
            let h = min(geo.size.height, geo.size.width / Self.aspect), w = h * Self.aspect
            ZStack(alignment: .topLeading) {
                Image("ExtruderArt").resizable().interpolation(.high).frame(width: w, height: h)
                // Heat glow under both nozzle tips while a nozzle is hot.
                Capsule().fill(Palette.heating.color.opacity(hot ? 0.6 : 0))
                    .frame(width: w * 0.55, height: h * 0.05)
                    .blur(radius: h * 0.02)
                    .offset(x: w * 0.14, y: h * 0.9)
            }
            .frame(width: w, height: h)
            .frame(width: geo.size.width, height: geo.size.height)
            .opacity(active ? 1 : 0.5)
        }
        .accessibilityHidden(true)
    }
}

extension String {
    /// Looks the string up as a catalog key; for accessibility text built from literals held in `String` parameters.
    var localizedKey: String { Bundle.main.localizedString(forKey: self, value: nil, table: nil) }
}
