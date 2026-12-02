import SwiftUI

/// Printer drawing with the four temperature pills in its corners (left/right nozzle, bed, chamber).
/// Shared by the Devices page and the Device Control page. Tapping a pill opens its temperature sheet.
struct PrinterMedia: View {
    let status: PrinterStatus?
    var height: CGFloat = 190
    var onTap: ((ControlSheet) -> Void)?

    private var extruders: [PrinterStatus.Extruder] { (status?.extruders ?? []).sorted { $0.id > $1.id } }
    private var dual: Bool { extruders.count > 1 }

    var body: some View {
        ZStack {
            PrinterIllustration(state: IllustrationState(status: status))
                .frame(height: height - 56)
                .padding(.horizontal, 70)
            VStack {
                HStack(alignment: .top) {
                    if dual {
                        pill(.nozzle(1), label: "L", temperature: extruders.first { $0.id == 1 }?.temperature) { NozzleGlyph() }
                        Spacer(minLength: Spacing.s)
                        pill(.nozzle(0), label: "R", temperature: extruders.first { $0.id == 0 }?.temperature) { NozzleGlyph() }
                    } else if let only = extruders.first {
                        pill(.nozzle(only.id), label: nil, temperature: only.temperature) { NozzleGlyph() }
                        Spacer(minLength: 0)
                    }
                }
                Spacer(minLength: 0)
                HStack(alignment: .bottom) {
                    pill(.bed, label: nil, temperature: status?.bed) { Image(systemName: "square.grid.3x3.square") }
                    Spacer(minLength: Spacing.s)
                    if status?.hasChamberHeater == true || status?.chamber != nil {
                        pill(.chamber, label: nil, temperature: status?.chamber) { Image(systemName: "thermometer.medium") }
                    }
                }
            }
            .padding(.horizontal, Spacing.l)
            .padding(.vertical, Spacing.l)
        }
        .frame(maxWidth: .infinity)
        .frame(height: height)
    }

    private func pill<Icon: View>(_ target: TemperatureTarget, label: String?, temperature: PrinterStatus.Temperature?,
                                  @ViewBuilder icon: () -> Icon) -> some View {
        let content = TempPill(label: label, temperature: temperature, icon: icon)
        return Group {
            if let onTap {
                Button { onTap(.temperature(target)) } label: { content }.buttonStyle(.plain)
            } else {
                content
            }
        }
        .accessibilityLabel(Self.name(target, label: label))
    }

    static func name(_ target: TemperatureTarget, label: String?) -> String {
        switch target {
        case .nozzle: label == "L" ? String(localized: "Left nozzle") : label == "R" ? String(localized: "Right nozzle") : String(localized: "Nozzle")
        case .bed: String(localized: "Heated bed")
        case .chamber: String(localized: "Chamber")
        }
    }
}

/// Translucent capsule: optional side letter, icon, current temperature and "/target°C".
struct TempPill<Icon: View>: View {
    let label: String?
    let temperature: PrinterStatus.Temperature?
    @ViewBuilder var icon: Icon

    var body: some View {
        HStack(spacing: Spacing.xs) {
            if let label { Text(label).font(.caption).foregroundStyle(.secondary) }
            icon.font(.caption).foregroundStyle(.secondary)
            TempReadout(temperature: temperature, numberFont: .subheadline.weight(.semibold))
        }
        // Never truncate the reading: the pill sizes to its content instead of the proposed width.
        .fixedSize()
        .padding(.horizontal, Spacing.m)
        .frame(minHeight: 32)
        .background(Palette.surface.color.opacity(0.78), in: .capsule)
        .contentShape(.capsule)
    }
}

/// Page indicator under the media card: the active page is a short accent bar, others grey dots.
struct PageDots: View {
    let count: Int
    let selected: Int

    var body: some View {
        HStack(spacing: 5) {
            ForEach(0..<count, id: \.self) { index in
                Capsule()
                    .fill(index == selected ? Palette.accent.color : Color.secondary.opacity(0.4))
                    .frame(width: index == selected ? 14 : 5, height: 5)
            }
        }
        .accessibilityHidden(true)
    }
}
