import SwiftUI

/// Fan cards with a toggle and -/+ steppers in 10 % steps. Changes are sent shortly after the last tap. The card follows
/// the live report; until the report reflects a sent value, the local value is shown.
struct FanSheet: View {
    let controls: ControlsModel
    let speeds: PrinterStatus.FanSpeeds
    let enabled: Bool
    var printing = false

    var body: some View {
        VStack(spacing: 0) {
            SheetHeader(title: "Fans")
            ScrollView {
                VStack(spacing: Spacing.m) {
                    ForEach(ControlFan.allCases) { fan in
                        FanCard(fan: fan, live: speeds.percent(for: fan), enabled: enabled, controls: controls)
                    }
                    if printing {
                        StatusBanner(role: .warning, message: "Print in progress: a fan change can affect the result.")
                    }
                    ControlOutcomeBanner(outcome: controls.outcome)
                }
                .padding(Spacing.l)
            }
        }
        .background(Palette.surface.color)
        .onAppear { controls.clearOutcome() }
    }
}

struct FanCard: View {
    let fan: ControlFan
    let live: Int?
    let enabled: Bool
    let controls: ControlsModel
    @State private var local: Int?
    @State private var sendTask: Task<Void, Never>?

    private var shown: Int { Int(FanDisplay.shown(local: local.map(Double.init), live: live)) }
    private static let onDefault = 50

    var body: some View {
        VStack(alignment: .leading, spacing: Spacing.m) {
            HStack {
                Label(fan.title, systemImage: "fan").font(.subheadline).foregroundStyle(.secondary)
                Spacer()
                Toggle(fan.title, isOn: Binding(get: { shown > 0 }, set: { set($0 ? Self.onDefault : 0) }))
                    .labelsHidden().tint(Palette.accent.color)
            }
            HStack {
                HStack(alignment: .firstTextBaseline, spacing: 2) {
                    Text("\(shown)").font(.title.weight(.bold)).monospacedDigit()
                    Text("%").font(.subheadline).foregroundStyle(.secondary)
                }
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(fan.title)
                .accessibilityValue(FanDisplay.text(local: local.map(Double.init), live: live))
                Spacer()
                stepButton("minus", delta: -ControlFan.step).disabled(shown <= 0)
                stepButton("plus", delta: ControlFan.step).disabled(shown >= 100)
            }
        }
        .padding(Spacing.l)
        .background(Palette.fill.color, in: .rect(cornerRadius: Radius.chip))
        .disabled(!enabled)
        .opacity(enabled ? 1 : 0.5)
        .onChange(of: live) { _, new in
            // The report caught up with the sent value: follow the live value again.
            if local == new { local = nil }
        }
    }

    private func stepButton(_ symbol: String, delta: Int) -> some View {
        Button { set(min(100, max(0, shown + delta))) } label: {
            Image(systemName: symbol).font(.body.weight(.medium))
                .frame(width: 56, height: Size.touchTarget)
                .background(Palette.surface.color.opacity(0.7), in: .rect(cornerRadius: 6))
        }
        .buttonStyle(.plain)
        .accessibilityLabel(delta > 0 ? Text("Higher") : Text("Lower"))
    }

    private func set(_ value: Int) {
        local = value
        sendTask?.cancel()
        sendTask = Task {
            try? await Task.sleep(for: .milliseconds(400))
            guard !Task.isCancelled else { return }
            if await !controls.send(ControlAction.Fan(fan: fan.rawValue, percent: value)) { local = nil }
        }
    }
}

/// What the card shows. Pure, so it is unit-tested.
nonisolated enum FanDisplay {
    static func shown(local: Double?, live: Int?) -> Double { local ?? Double(live ?? 0) }

    /// "40%", or "target 40% · now 20%" while the report differs from the chosen value.
    static func text(local: Double?, live: Int?) -> String {
        guard let local, Int(local) != live else { return "\(live ?? 0)%" }
        let target = "\(Int(local))%"
        let now = live.map { "\($0)%" } ?? String(localized: "unknown")
        return String(localized: "target \(target) · now \(now)")
    }
}
