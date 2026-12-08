import SwiftUI

/// Rounded surface used for every dashboard block. Optional status tint (e.g. problems).
struct Card<Content: View>: View {
    var role: StatusRole?
    @ViewBuilder var content: Content

    var body: some View {
        content
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(Spacing.l)
            .cardBackground(role: role, radius: Radius.card)
    }
}

extension View {
    /// Card fill (and, for status roles, tint + hairline border) without padding.
    func cardBackground(role: StatusRole? = nil, radius: CGFloat = Radius.card) -> some View {
        background(role?.tint ?? Palette.cardSurface.color, in: .rect(cornerRadius: radius))
            .overlay {
                if let role, role.colors != nil {
                    RoundedRectangle(cornerRadius: radius).strokeBorder(role.border, lineWidth: 1)
                }
            }
    }

    /// Animates value changes unless Reduce Motion is on.
    func motionSafe<V: Equatable>(_ animation: Animation = .default, value: V) -> some View {
        modifier(MotionSafe(animation: animation, value: value))
    }
}

private struct MotionSafe<V: Equatable>: ViewModifier {
    let animation: Animation
    let value: V
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    func body(content: Content) -> some View {
        content.animation(reduceMotion ? nil : animation, value: value)
    }
}
