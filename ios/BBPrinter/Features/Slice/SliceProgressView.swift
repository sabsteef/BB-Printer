import SwiftUI

/// Stages, elapsed time and cancel while the NAS slices; at the end a way into the print sheet.
struct SliceProgressView: View {
    let model: SliceProgressModel
    let files: FilesModel
    /// Back to the setup form (after a failure or cancel).
    let onChangeSetup: () -> Void
    let onClose: () -> Void

    var body: some View {
        List {
            Section {
                header
            }
            .listRowBackground(Color.clear)
            Section("Progress") {
                ForEach(SliceState.steps, id: \.self) { step in stepRow(step) }
            }
            actions
        }
        .task { await model.run() }
        .interactiveDismissDisabled(!model.isFinished)
    }

    @ViewBuilder private var header: some View {
        switch model.phase {
        case .running(let state):
            VStack(alignment: .leading, spacing: Spacing.xs) {
                Text(model.title).font(Typography.sectionTitle)
                Text(SliceText.title(state)).font(Typography.body).foregroundStyle(.secondary)
                // Elapsed time ticks once a second; VoiceOver reads the stage changes instead of every tick.
                Text("Elapsed \(SliceText.elapsed(model.elapsedSeconds))")
                    .font(Typography.metric.monospacedDigit())
                    .accessibilityHidden(true)
            }
        case .done:
            VStack(alignment: .leading, spacing: Spacing.s) {
                StatusBanner(role: .success, message: String(localized: "Sliced and sent to the printer. Check the plate and start printing."))
                ForEach(model.needs, id: \.index) { need in
                    VStack(alignment: .leading, spacing: Spacing.xxs) {
                        Text(SliceText.needLine(need)).font(Typography.body)
                        if let problem = SliceText.needProblem(need) {
                            Label(problem, systemImage: StatusRole.warning.symbol)
                                .font(Typography.meta).foregroundStyle(StatusRole.warning.foreground)
                        }
                    }
                    .accessibilityElement(children: .combine)
                }
            }
        case .failed(let advice):
            StatusBanner(role: .error, message: advice.text)
        case .canceled:
            StatusBanner(role: .warning, message: String(localized: "Slicing was cancelled."))
        }
    }

    private func stepRow(_ step: SliceState) -> some View {
        let status = model.status(of: step)
        return HStack(spacing: Spacing.m) {
            Group {
                switch status {
                case .complete: Image(systemName: "checkmark.circle.fill").foregroundStyle(StatusRole.success.foreground)
                case .current: ProgressView()
                case .pending: Image(systemName: "circle").foregroundStyle(.secondary)
                }
            }
            .frame(width: 24, height: 24)
            Text(SliceText.title(step)).font(Typography.body).foregroundStyle(status == .pending ? .secondary : .primary)
        }
        .frame(minHeight: Size.touchTarget)
        .accessibilityElement(children: .combine)
        .accessibilityValue(status == .complete ? Text("Done") : status == .current ? Text("In progress") : Text("Waiting"))
    }

    @ViewBuilder private var actions: some View {
        Section {
            switch model.phase {
            case .running:
                Button("Cancel slicing", role: .destructive) { Task { await model.cancel() } }
                    .disabled(model.isCancelling)
            case .done(let file):
                NavigationLink("Continue to print") { FileDetailView(files: files, file: file) }
                    .font(Typography.cardTitle)
            case .failed(let advice):
                if advice.action == .changeSetup { Button("Change settings", action: onChangeSetup) }
                if advice.action == .retry { Button("Back to settings", action: onChangeSetup) }
                Button("Close sheet", action: onClose)
            case .canceled:
                Button("Back to settings", action: onChangeSetup)
                Button("Close sheet", action: onClose)
            }
        }
    }
}
