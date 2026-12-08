import SwiftUI

/// Texts of the task card. Pure, so they are unit-tested.
nonisolated enum TaskCardText {
    /// "56m remaining" / "1h 5m remaining" (units follow the locale).
    static func remaining(minutes: Int) -> String {
        let time = Duration.seconds(max(minutes, 1) * 60).formatted(.units(allowed: [.hours, .minutes], width: .narrow))
        return String(localized: "\(time) remaining")
    }

    static var noJob: String { String(localized: "No print job") }

    static func title(_ state: PrinterStatus.JobState) -> String {
        switch state {
        case .idle, .other: String(localized: "Printer is free")
        default: state.title
        }
    }

    static func subtitle(_ status: PrinterStatus) -> String {
        switch status.jobState {
        case .idle, .other: String(localized: "Start a print now!")
        default: status.jobName ?? noJob
        }
    }
}

/// White task card: idle variant links to the files; a running or paused print shows progress and Skip / Pause / Stop.
struct TaskCard: View {
    let model: DashboardModel
    let status: PrinterStatus
    let onFiles: () -> Void
    @State private var confirmingStop = false
    @State private var skipping = false

    private var available: ControlsAvailability {
        ControlsAvailability(deviceTrusted: model.session.isTrusted, printerOnline: model.printerOnline,
                             hasPendingCommand: model.pendingCommand != nil,
                             jobState: status.jobState, hasLightState: status.chamberLightOn != nil)
    }

    var body: some View {
        Group {
            if status.jobState.isActive { printing } else { idle }
        }
        .pageCard()
        .confirmationDialog("Stop the print?", isPresented: $confirmingStop, titleVisibility: .visible) {
            Button("Stop print", role: .destructive) { Task { await model.send(.stop) } }
        } message: {
            Text("The current print will be aborted. This cannot be undone.")
        }
        .sheet(isPresented: $skipping) { SkipObjectsSheet(gateway: SessionExtrasGateway(session: model.session)) }
    }

    private var thumbnail: some View {
        RoundedRectangle(cornerRadius: Radius.chip).fill(Palette.fill.color)
            .frame(width: 56, height: 56)
            .overlay { Image(systemName: "cube").font(.title3).foregroundStyle(.secondary) }
            .accessibilityHidden(true)
    }

    private var idle: some View {
        Button(action: onFiles) {
            HStack(spacing: Spacing.m) {
                thumbnail
                VStack(alignment: .leading, spacing: 2) {
                    Text(TaskCardText.title(status.jobState)).font(.subheadline.weight(.semibold))
                    Text(TaskCardText.subtitle(status)).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                }
                Spacer()
                Image(systemName: "chevron.right").font(.caption.weight(.semibold)).foregroundStyle(.secondary)
            }
            .padding(Spacing.l)
            .foregroundStyle(.primary)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityHint("Opens the files")
    }

    private var printing: some View {
        VStack(alignment: .leading, spacing: Spacing.m) {
            HStack(spacing: Spacing.m) {
                thumbnail
                VStack(alignment: .leading, spacing: Spacing.xs) {
                    Text(status.jobName ?? TaskCardText.noJob).font(.subheadline.weight(.semibold)).lineLimit(1)
                    HStack(alignment: .firstTextBaseline) {
                        HStack(alignment: .firstTextBaseline, spacing: 1) {
                            Text("\(status.shownPercent)").font(.title3.weight(.bold)).monospacedDigit()
                                .contentTransition(.numericText())
                            Text("%").font(.caption)
                        }
                        .foregroundStyle(stateColor)
                        Spacer()
                        if let minutes = status.remainingMinutes {
                            Text(TaskCardText.remaining(minutes: minutes)).font(.caption).foregroundStyle(.secondary)
                        }
                    }
                }
            }
            ProgressView(value: Double(status.shownPercent), total: 100).tint(stateColor)
            Text(stageLine).font(.caption).foregroundStyle(.secondary).monospacedDigit()
            if !model.session.isTrusted {
                Button { model.session.requestLogin() } label: {
                    Label("Log in to control", systemImage: "lock").font(.subheadline)
                        .frame(maxWidth: .infinity, minHeight: Size.touchTarget, alignment: .leading)
                }
            }
            actions
        }
        .padding(Spacing.l)
        .accessibilityElement(children: .contain)
    }

    private var stateColor: Color { status.jobState == .paused ? Palette.heating.color : Palette.accent.color }

    private var stageLine: String {
        if let layer = status.layer, let total = status.totalLayers { return String(localized: "\(status.jobState.title) · layer \(layer)/\(total)") }
        return status.jobState.title
    }

    private var actions: some View {
        HStack(spacing: Spacing.s) {
            actionButton("Skip", "forward.end", enabled: model.session.isTrusted && model.printerOnline) { skipping = true }
            if status.jobState == .paused {
                actionButton("Resume", "play.fill", enabled: available.resume) { Task { await model.send(.resume) } }
            } else {
                actionButton("Pause", "pause.fill", enabled: available.pause) { Task { await model.send(.pause) } }
            }
            actionButton("Stop", "stop.fill", tint: StatusRole.error.foreground, enabled: available.stop) { confirmingStop = true }
        }
    }

    private func actionButton(_ title: LocalizedStringKey, _ symbol: String, tint: Color = .primary, enabled: Bool,
                              action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Label { Text(title) } icon: { Image(systemName: symbol).foregroundStyle(tint) }
                .font(.subheadline).foregroundStyle(.primary).lineLimit(1).minimumScaleFactor(0.8)
                .frame(maxWidth: .infinity, minHeight: 40)
                .background(Palette.fill.color, in: .rect(cornerRadius: Radius.chip))
        }
        .buttonStyle(.plain)
        .disabled(!enabled)
        .opacity(enabled ? 1 : 0.4)
    }
}
