import SwiftUI

/// Sets a nozzle, bed or chamber target: numeric field with "°C", short explanation, preset pills and "Done".
struct TemperatureSheet: View {
    let controls: ControlsModel
    let status: PrinterStatus
    let target: TemperatureTarget
    @State private var text: String
    @FocusState private var focused: Bool
    @Environment(\.dismiss) private var dismiss

    init(controls: ControlsModel, status: PrinterStatus, target: TemperatureTarget) {
        self.controls = controls
        self.status = status
        self.target = target
        _text = State(initialValue: String(Self.initialValue(for: target, status: status)))
    }

    static func current(for target: TemperatureTarget, status: PrinterStatus) -> PrinterStatus.Temperature? {
        switch target {
        case .nozzle(let id): status.extruders.first { $0.id == id }?.temperature
        case .bed: status.bed
        case .chamber: status.chamber
        }
    }

    static func initialValue(for target: TemperatureTarget, status: PrinterStatus) -> Int {
        if let goal = current(for: target, status: status)?.target { return Int(goal.rounded()) }
        return 0
    }

    private var value: Int? { text.isEmpty ? 0 : Int(text) }
    private var isValid: Bool { value.map(target.isValid) ?? false }

    var body: some View {
        VStack(spacing: 0) {
            SheetHeader(title: target.title)
            VStack(alignment: .leading, spacing: Spacing.l) {
                field
                HStack(alignment: .center, spacing: Spacing.l) {
                    PrinterIllustration(state: illustration).frame(width: 110, height: 100)
                    Text(target.explanation).font(.subheadline).foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if !isValid {
                    Text(target.limitHint).font(.footnote).foregroundStyle(StatusRole.error.foreground)
                }
                if status.jobState.isActive {
                    StatusBanner(role: .warning, message: "Print in progress: a temperature change can affect the result.")
                }
                ControlOutcomeBanner(outcome: controls.outcome)
            }
            .padding(Spacing.l)
            Spacer(minLength: 0)
        }
        .background(Palette.surface.color)
        .safeAreaInset(edge: .bottom, spacing: 0) { presetBar }
        .onAppear { controls.clearOutcome(); focused = true }
    }

    private var field: some View {
        HStack {
            TextField("", text: $text, prompt: Text("0"))
                .keyboardType(.numberPad)
                .focused($focused)
                .tint(Palette.accent.color)
                .font(.title3)
                .onChange(of: text) { _, new in text = String(new.filter(\.isNumber).prefix(3)) }
                .accessibilityLabel(target.title)
            Text("°C").foregroundStyle(.secondary)
        }
        .padding(.horizontal, Spacing.l)
        .frame(height: 48)
        .background(Palette.fill.color, in: .rect(cornerRadius: Radius.chip))
    }

    private var presetBar: some View {
        HStack(spacing: Spacing.s) {
            ForEach(target.presets, id: \.self) { preset in pill("\(preset)°C") { text = String(preset) } }
            pill(String(localized: "Off")) { text = "0" }
            Spacer(minLength: 0)
            Button("Done") {
                guard let value, isValid else { return }
                Task { if await controls.send(target.action(temp: value)) { dismiss() } }
            }
            .font(.body.weight(.semibold))
            .foregroundStyle(Palette.accent.color)
            .frame(minHeight: Size.touchTarget)
            .disabled(!isValid || controls.isBusy)
        }
        .padding(.horizontal, Spacing.l)
        .padding(.vertical, Spacing.xs)
        .background(Palette.fill.color)
    }

    private func pill(_ title: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Text(title).font(.subheadline).monospacedDigit()
                .padding(.horizontal, Spacing.m)
                .frame(minHeight: 36)
                .background(Palette.surface.color, in: .capsule)
        }
        .buttonStyle(.plain)
    }

    private var illustration: IllustrationState {
        switch target {
        case .nozzle: IllustrationState(hotNozzles: [0, 1])
        case .bed: IllustrationState(bedHot: true)
        case .chamber: IllustrationState(lightOn: true)
        }
    }
}
