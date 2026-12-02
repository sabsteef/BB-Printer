import SwiftUI

/// "AMS settings": when the AMS reads filament tags and whether it estimates the remaining filament.
struct AMSSettingsView: View {
    @State private var model: AMSSettingsModel
    let dashboard: DashboardModel

    init(dashboard: DashboardModel) {
        self.init(dashboard: dashboard, model: AMSSettingsModel(gateway: SessionExtrasGateway(session: dashboard.session)))
    }

    init(dashboard: DashboardModel, model: AMSSettingsModel) {
        self.dashboard = dashboard
        _model = State(initialValue: model)
    }

    private var idle: Bool {
        CalibrationAvailability.canStart(jobState: dashboard.status?.jobState, printerOnline: dashboard.printerOnline, deviceTrusted: true)
    }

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
                SettingsGroup(header: String(localized: "Read filament tags"),
                              footer: String(localized: "Settings can only be changed while the printer is idle. A switch with an unknown state counts as off when you change another one.")) {
                    row(String(localized: "Read tags at startup"),
                        String(localized: "The AMS reads the filament tags when the printer is switched on."), .startupRead)
                    row(String(localized: "Read tags on insert"),
                        String(localized: "The AMS reads the tag when you insert a new spool."), .trayRead)
                }
                SettingsGroup {
                    row(String(localized: "Estimate remaining filament"),
                        String(localized: "The AMS estimates how much filament is left on a spool."), .remainCalibrate)
                }
            }
        }
        .navigationTitle("AMS settings")
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await model.load() }
        .task { await model.load() }
        .alert("Command failed", isPresented: Binding(get: { model.message != nil }, set: { if !$0 { model.message = nil } })) {
            Button("OK", role: .cancel) {}
        } message: {
            Text(model.message ?? "")
        }
    }

    private func row(_ title: String, _ detail: String, _ flag: AMSSettingsModel.Flag) -> some View {
        let known = model.value(flag) != nil
        return SettingsToggleRow(title: title, detail: known ? detail : String(localized: "\(detail) State unknown."),
                                 isOn: Binding(get: { model.value(flag) ?? false }, set: { value in Task { await model.set(flag, to: value) } }))
            .disabled(model.isSending || !idle)
    }
}
