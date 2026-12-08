import SwiftUI

/// "Printopties": AI detections and general printer switches.
struct PrintOptionsView: View {
    let model: PrinterOptionsModel
    let dashboard: DashboardModel

    private var detections: [PrinterOption] { model.visibleOptions.filter { PrinterOptionText.detectionKeys.contains($0.key) } }
    private var general: [PrinterOption] { model.visibleOptions.filter { !PrinterOptionText.detectionKeys.contains($0.key) } }

    var body: some View {
        SettingsPage {
            if !dashboard.session.isTrusted {
                Button("Sign in to control", systemImage: "lock") { dashboard.session.requestLogin() }
                    .frame(maxWidth: .infinity, minHeight: Size.touchTarget, alignment: .leading)
                    .accessibilityHint("Opens the sign-in screen")
            }
            switch model.phase {
            case .loading:
                ProgressView("Loading settings...").frame(maxWidth: .infinity, minHeight: 120)
            case .failed(let text):
                ContentUnavailableView {
                    Label("Loading failed", systemImage: "wifi.exclamationmark")
                } description: { Text(text) } actions: {
                    Button("Try again") { Task { await model.load() } }
                }
            case .loaded:
                if !detections.isEmpty {
                    SettingsGroup(header: String(localized: "AI detections"),
                                  footer: String(localized: "The printer sends an alert or pauses when one of these problems is detected.")) {
                        ForEach(detections) { toggleRow($0) }
                    }
                }
                if !general.isEmpty {
                    SettingsGroup(header: String(localized: "General"),
                                  footer: String(localized: "A switch with an unknown state is only set after the printer has accepted the command.")) {
                        ForEach(general) { toggleRow($0) }
                    }
                }
            }
        }
        .navigationTitle("Print options")
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await model.load() }
        .task { await model.load() }
        .alert("Command failed", isPresented: Binding(get: { model.message != nil }, set: { if !$0 { model.message = nil } })) {
            Button("OK", role: .cancel) {}
        } message: {
            Text(model.message ?? "")
        }
    }

    @ViewBuilder private func toggleRow(_ option: PrinterOption) -> some View {
        if let text = PrinterOptionText.entry(for: option.key) {
            SettingsToggleRow(title: text.title,
                              detail: option.enabled == nil ? String(localized: "\(text.detail) State unknown.") : text.detail,
                              isOn: Binding(get: { option.enabled ?? false }, set: { value in Task { await model.toggle(option.key, to: value) } }))
                .disabled(model.pendingKey != nil || !dashboard.printerOnline)
        }
    }
}
