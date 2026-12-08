import SwiftUI

/// Speed level picker; only usable while a print runs or is paused. Tap applies and closes.
struct SpeedSheet: View {
    let controls: ControlsModel
    let status: PrinterStatus
    let enabled: Bool
    @Environment(\.dismiss) private var dismiss

    /// Top to bottom like the printer screen: fastest first.
    private var levels: [PrinterCommand.SpeedLevel] { PrinterCommand.SpeedLevel.allCases.reversed() }

    var body: some View {
        VStack(spacing: 0) {
            SheetHeader(title: "Speed")
            ForEach(levels) { level in
                let selected = status.speedLevel == level
                Button {
                    Task { if await controls.send(CoreAction.Speed(level: level.rawValue)) { dismiss() } }
                } label: {
                    Text("\(level.title) (\(level.percent)%)")
                        .font(.body.weight(selected ? .semibold : .regular))
                        .foregroundStyle(selected ? Palette.accent.color : Color.primary)
                        .frame(maxWidth: .infinity, minHeight: 52)
                        .background(selected ? Palette.fill.color : Color.clear)
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(selected ? .isSelected : [])
                .disabled(!enabled || controls.isBusy)
                .opacity(enabled ? 1 : 0.45)
            }
            if !enabled {
                Text("Speed can only be changed during a print or pause.")
                    .font(.footnote).foregroundStyle(.secondary).multilineTextAlignment(.center)
                    .padding(Spacing.l)
            }
            ControlOutcomeBanner(outcome: controls.outcome).padding(.horizontal, Spacing.l)
            Spacer(minLength: 0)
        }
        .background(Palette.surface.color)
        .onAppear { controls.clearOutcome() }
    }
}

extension PrinterCommand.SpeedLevel {
    /// Speed as a percentage of the standard profile.
    var percent: Int {
        switch self {
        case .silent: 50
        case .standard: 100
        case .sport: 124
        case .ludicrous: 166
        }
    }
}
