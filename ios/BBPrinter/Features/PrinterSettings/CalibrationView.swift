import SwiftUI

extension CalibrationAvailability {
    struct Input: Equatable {
        let jobState: PrinterStatus.JobState?
        let printerOnline: Bool
        let deviceTrusted: Bool
    }

    static func canStart(_ input: Input) -> Bool {
        canStart(jobState: input.jobState, printerOnline: input.printerOnline, deviceTrusted: input.deviceTrusted)
    }

    /// The bridge runs one calibration per request; a printer that is busy refuses a second. Choosing a
    /// step therefore replaces the previous choice.
    static func choose(_ kind: String, current: String?, on: Bool) -> String? {
        on ? kind : (current == kind ? nil : current)
    }
}

/// "Kalibratie": pick a step with the switches, confirm that the plate is empty, start.
struct CalibrationView: View {
    let model: PrinterOptionsModel
    let dashboard: DashboardModel
    @State private var selected: String?
    @State private var plateClear = false
    @State private var confirming = false
    @State private var sending = false
    @State private var bannerDismissed = false

    private var availability: CalibrationAvailability.Input {
        .init(jobState: dashboard.status?.jobState, printerOnline: dashboard.printerOnline, deviceTrusted: dashboard.session.isTrusted)
    }

    var body: some View {
        SettingsPage {
            if !bannerDismissed { infoBanner }
            if let reason = CalibrationAvailability.reasonUnavailable(jobState: availability.jobState, printerOnline: availability.printerOnline) {
                StatusBanner(role: .warning, message: reason)
            }
            Text("Choose a calibration step:").font(Typography.body).frame(maxWidth: .infinity, alignment: .leading)
                .padding(.bottom, -Spacing.m)
            SettingsGroup(footer: String(localized: "The toolhead and the bed move during calibration. Clear everything off the plate.")) {
                ForEach(model.visibleCalibrations, id: \.self) { kind in
                    SettingsToggleRow(title: PrinterOptionText.calibrationTitle(kind) ?? kind,
                                      detail: PrinterOptionText.calibrationDetail(kind),
                                      suffix: PrinterOptionText.calibrationMinutes(kind).map { String(localized: "(\($0) min)") },
                                      isOn: Binding(get: { selected == kind },
                                                    set: { selected = CalibrationAvailability.choose(kind, current: selected, on: $0) }))
                }
                SettingsToggleRow(title: String(localized: "Build plate is empty"), isOn: $plateClear)
            }
            if model.calibrationSent { StatusBanner(role: .success, message: String(localized: "The printer accepted the calibration.")) }
        }
        .navigationTitle("Calibration")
        .navigationBarTitleDisplayMode(.inline)
        .safeAreaInset(edge: .bottom) {
            SettingsBottomButton(title: String(localized: "Start calibration")) { confirming = true }
                .disabled(sending || !CalibrationAvailability.canConfirm(selected: selected, plateClear: plateClear,
                                                                       available: CalibrationAvailability.canStart(availability)))
        }
        .confirmationDialog("Start calibration?", isPresented: $confirming, titleVisibility: .visible) {
            Button("Start calibration") {
                guard let kind = selected else { return }
                Task {
                    sending = true
                    await model.calibrate(kind)
                    sending = false
                }
            }
        } message: {
            Text("The printer will move. Make sure the bed is empty and nothing is in the way.")
        }
        .alert("Command failed", isPresented: Binding(get: { model.message != nil }, set: { if !$0 { model.message = nil } })) {
            Button("OK", role: .cancel) {}
        } message: { Text(model.message ?? "") }
    }

    private var infoBanner: some View {
        HStack(alignment: .top, spacing: Spacing.m) {
            Image(systemName: "info.circle.fill").foregroundStyle(Color.accentColor).accessibilityHidden(true)
            Text("The calibration program checks the printer's condition itself to limit deviations.")
                .font(Typography.body)
            Spacer(minLength: 0)
            Button { bannerDismissed = true } label: { Image(systemName: "xmark").font(.footnote.weight(.semibold)) }
                .accessibilityLabel("Close explanation")
                .frame(width: Size.touchTarget, height: Size.touchTarget)
                .padding(-Spacing.m)
        }
        .padding(Spacing.m)
        .background(Color.accentColor.opacity(0.12), in: .rect(cornerRadius: Radius.chip))
    }
}
