import SwiftUI

/// Grouped-card building blocks shared by the device-settings pages and the Me tab: grey page,
/// white rounded cards, hairline between rows, chevron on the right. Local to these features.

enum SettingsColors {
    static let page = Color(.systemGroupedBackground)
    static let card = Color(.secondarySystemGroupedBackground)
    static let fill = Color(.tertiarySystemFill)
}

/// Tests set this to draw a page without its `ScrollView` (an `ImageRenderer` cannot render those).
private struct StaticLayoutKey: EnvironmentKey { static let defaultValue = false }
extension EnvironmentValues {
    var settingsStaticLayout: Bool {
        get { self[StaticLayoutKey.self] }
        set { self[StaticLayoutKey.self] = newValue }
    }
}

struct SettingsPage<Content: View>: View {
    @ViewBuilder var content: Content
    @Environment(\.settingsStaticLayout) private var staticLayout

    var body: some View {
        let stack = VStack(spacing: Spacing.xl) { content }
            .padding(.horizontal, Spacing.l)
            .padding(.vertical, Spacing.m)
        Group {
            if staticLayout { stack.frame(maxHeight: .infinity, alignment: .top) } else { ScrollView { stack } }
        }
        .background(SettingsColors.page)
    }
}

/// One white card. Rows are separated by an inset hairline.
struct SettingsGroup<Content: View>: View {
    var header: String?
    var footer: String?
    @ViewBuilder var content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: Spacing.s) {
            if let header {
                Text(header).font(Typography.sectionTitle).padding(.horizontal, Spacing.xs)
                    .accessibilityAddTraits(.isHeader)
            }
            VStack(spacing: 0) {
                Group(subviews: content) { rows in
                    ForEach(rows.indices, id: \.self) { index in
                        rows[index]
                        if index < rows.count - 1 { Divider().padding(.leading, Spacing.l) }
                    }
                }
            }
            .frame(maxWidth: .infinity)
            .background(SettingsColors.card, in: .rect(cornerRadius: Radius.tile))
            if let footer {
                Text(footer).font(Typography.meta).foregroundStyle(.secondary).padding(.horizontal, Spacing.xs)
            }
        }
    }
}

/// Label of a navigation row: title (and optional symbol) left, value and chevron right.
struct SettingsRowLabel: View {
    let title: String
    var symbol: String?
    var value: String?
    var detail: String?
    var role: ButtonRole?
    var showsChevron = true

    var body: some View {
        HStack(spacing: Spacing.m) {
            if let symbol {
                Image(systemName: symbol).font(.body).frame(width: 24).foregroundStyle(.secondary).accessibilityHidden(true)
            }
            VStack(alignment: .leading, spacing: Spacing.xxs) {
                Text(title).font(.body).foregroundStyle(role == .destructive ? Palette.error.foreground.color : .primary)
                if let detail { Text(detail).font(Typography.meta).foregroundStyle(.secondary) }
            }
            Spacer(minLength: Spacing.s)
            if let value { Text(value).font(Typography.body).foregroundStyle(.secondary).lineLimit(1) }
            if showsChevron {
                Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(.tertiary).accessibilityHidden(true)
            }
        }
        .padding(.horizontal, Spacing.l)
        .frame(minHeight: 52)
        .contentShape(.rect)
    }
}

/// A `NavigationLink` styled as a settings row.
struct SettingsLink<Destination: View>: View {
    let title: String
    var symbol: String?
    var value: String?
    var detail: String?
    @ViewBuilder var destination: Destination

    var body: some View {
        NavigationLink { destination } label: { SettingsRowLabel(title: title, symbol: symbol, value: value, detail: detail) }
            .buttonStyle(.plain)
    }
}

struct SettingsToggleRow: View {
    let title: String
    var detail: String?
    var suffix: String?
    @Binding var isOn: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: Spacing.xs) {
            Toggle(isOn: $isOn) {
                HStack(spacing: Spacing.xs) {
                    Text(title).font(.body)
                    if let suffix { Text(suffix).font(.body).foregroundStyle(Color.accentColor) }
                }
            }
            if let detail { Text(detail).font(Typography.meta).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true) }
        }
        .padding(.horizontal, Spacing.l).padding(.vertical, Spacing.m)
        .frame(minHeight: 52)
    }
}

/// Equal-width segments on a grey fill; the chosen one gets the accent tint, border and text.
struct SettingsSegments<Value: Hashable>: View {
    let options: [(value: Value, title: String)]
    @Binding var selection: Value

    var body: some View {
        HStack(spacing: Spacing.s) {
            ForEach(options.indices, id: \.self) { index in
                let option = options[index]
                let chosen = option.value == selection
                Button { selection = option.value } label: {
                    Text(option.title).font(Typography.body.weight(chosen ? .semibold : .regular))
                        .foregroundStyle(chosen ? Color.accentColor : .primary)
                        .frame(maxWidth: .infinity, minHeight: 40)
                        .background(chosen ? Color.accentColor.opacity(0.12) : SettingsColors.fill, in: .rect(cornerRadius: Radius.chip))
                        .overlay { RoundedRectangle(cornerRadius: Radius.chip).strokeBorder(chosen ? Color.accentColor : .clear, lineWidth: 1) }
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(chosen ? .isSelected : [])
            }
        }
    }
}

/// Full-width primary button pinned to the bottom of a page.
struct SettingsBottomButton: View {
    let title: String
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            Text(title).font(.body.weight(.semibold)).frame(maxWidth: .infinity, minHeight: 50)
        }
        .buttonStyle(.borderedProminent)
        .buttonBorderShape(.roundedRectangle(radius: Radius.chip))
        .padding(.horizontal, Spacing.l).padding(.vertical, Spacing.s)
        .background(SettingsColors.page)
    }
}
