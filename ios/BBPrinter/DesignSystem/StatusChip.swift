import SwiftUI

/// Capsule with symbol and text in a status colour. Never colour-only.
struct StatusChip: View {
    let role: StatusRole
    let text: String
    var symbol: String?

    var body: some View {
        Label {
            Text(LocalizedStringKey(text))
        } icon: {
            Image(systemName: symbol ?? role.symbol)
        }
        .font(Typography.chip)
        .foregroundStyle(role.foreground)
        .padding(.horizontal, Spacing.s)
        .padding(.vertical, Spacing.xs)
        .background(role.tint, in: .rect(cornerRadius: Radius.chip))
        .overlay(RoundedRectangle(cornerRadius: Radius.chip).strokeBorder(role.border, lineWidth: 1))
        .accessibilityElement(children: .combine)
    }
}
