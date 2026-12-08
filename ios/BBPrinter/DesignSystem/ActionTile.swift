import SwiftUI

/// Icon-over-caption tile for "Device Control" style actions. Minimum 44 pt, label always visible.
struct TileLabel<Icon: View>: View {
    let title: String
    var role: StatusRole = .neutral
    @ViewBuilder var icon: Icon
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    var body: some View {
        VStack(spacing: Spacing.xs) {
            icon
                .font(.title3)
                .frame(minHeight: 28)
            Text(LocalizedStringKey(title))
                .font(Typography.tileLabel)
                .lineLimit(dynamicTypeSize.isAccessibilitySize ? nil : 2)
                .multilineTextAlignment(.center)
                .minimumScaleFactor(0.8)
        }
        .foregroundStyle(role == .neutral ? AnyShapeStyle(.primary) : AnyShapeStyle(role.foreground))
        .frame(maxWidth: .infinity, minHeight: Size.touchTarget)
    }
}

struct TileButtonStyle: ButtonStyle {
    @Environment(\.isEnabled) private var isEnabled

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .padding(.vertical, Spacing.m)
            .padding(.horizontal, Spacing.s)
            .background(Palette.cardSurface.color, in: .rect(cornerRadius: Radius.tile))
            .overlay {
                RoundedRectangle(cornerRadius: Radius.tile)
                    .fill(.primary.opacity(configuration.isPressed ? 0.08 : 0))
            }
            .opacity(isEnabled ? 1 : 0.4)
            .contentShape(.rect(cornerRadius: Radius.tile))
    }
}

/// A `Button` wrapped as a tile.
struct ActionTile<Icon: View>: View {
    let title: String
    var role: StatusRole = .neutral
    let action: () -> Void
    @ViewBuilder var icon: Icon

    var body: some View {
        Button(role: role.buttonRole, action: action) {
            TileLabel(title: title, role: role) { icon }
        }
        .buttonStyle(TileButtonStyle())
        .accessibilityLabel(LocalizedStringKey(title))
    }
}
