import SwiftUI

/// Temperature tile: icon + title, current value, optional target. Value is coloured by trend
/// (heating orange, cooling blue) plus an arrow; the spoken value states the trend too.
struct StatTile<Icon: View>: View {
    let title: String
    let temperature: PrinterStatus.Temperature?
    var highlighted = false
    @ViewBuilder var icon: Icon

    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    private var wraps: Bool { dynamicTypeSize.isAccessibilitySize }
    private var trend: TemperatureTrend { TemperatureTrend(temperature) }

    var body: some View {
        VStack(alignment: .leading, spacing: Spacing.xs) {
            Label {
                Text(LocalizedStringKey(title))
            } icon: {
                icon
            }
            .font(Typography.meta)
            .foregroundStyle(highlighted ? AnyShapeStyle(.tint) : AnyShapeStyle(.secondary))
            .lineLimit(wraps ? nil : 1)
            HStack(alignment: .firstTextBaseline, spacing: Spacing.xs) {
                Text(temperature.map { "\(Int($0.current.rounded()))°" } ?? "–")
                    .font(Typography.metric)
                    .monospacedDigit()
                    .foregroundStyle(trend.color)
                    .layoutPriority(1)
                if let symbol = trend.symbol {
                    Image(systemName: symbol)
                        .font(Typography.metricTarget.weight(.bold))
                        .foregroundStyle(trend.color)
                        .accessibilityHidden(true)
                }
                if let target = temperature?.target {
                    Text("/ \(Int(target.rounded()))°")
                        .font(Typography.metricTarget)
                        .foregroundStyle(.secondary)
                        .monospacedDigit()
                }
            }
        }
        .lineLimit(wraps ? nil : 1)
        .minimumScaleFactor(wraps ? 1 : 0.6)
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(Spacing.l)
        .cardBackground()
        .overlay {
            if highlighted {
                RoundedRectangle(cornerRadius: Radius.card).strokeBorder(.tint, lineWidth: 1.5)
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(LocalizedStringKey(title))
        .accessibilityValue(spokenValue)
    }

    private var spokenValue: String {
        guard let temperature else { return String(localized: "unknown") }
        var parts = [String(localized: "\(Int(temperature.current.rounded())) degrees")]
        if let target = temperature.target, target > 0 { parts.append(String(localized: "target \(Int(target.rounded()))")) }
        if !trend.spoken.isEmpty { parts.append(trend.spoken) }
        if highlighted { parts.append(String(localized: "active")) }
        return parts.joined(separator: ", ")
    }
}
