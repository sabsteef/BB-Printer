import SwiftUI

/// "Safety options": door check with its action. Idle heating protection only shows when the printer offers it.
struct SafetyOptionsView: View {
    @State private var model: SafetySettingsModel
    let dashboard: DashboardModel

    init(dashboard: DashboardModel) {
        self.init(dashboard: dashboard, model: SafetySettingsModel(gateway: SessionExtrasGateway(session: dashboard.session)))
    }

    init(dashboard: DashboardModel, model: SafetySettingsModel) {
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
                loaded
            }
        }
        .navigationTitle("Safety options")
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await model.load() }
        .task { await model.load() }
        .alert("Command failed", isPresented: Binding(get: { model.message != nil }, set: { if !$0 { model.message = nil } })) {
            Button("OK", role: .cancel) {}
        } message: {
            Text(model.message ?? "")
        }
    }

    @ViewBuilder private var loaded: some View {
        let door = model.settings.door
        if !door.supported && !model.settings.idleHeating.supported {
            StatusBanner(role: .info, message: String(localized: "This printer offers no safety options over LAN."))
        }
        if door.supported {
            SettingsGroup(footer: String(localized: "Settings can only be changed while the printer is idle.")) {
                VStack(alignment: .leading, spacing: Spacing.m) {
                    let detail = String(localized: "Notifies or pauses when the door opens during printing.")
                    SettingsToggleRow(title: String(localized: "Door detection"),
                                      detail: model.doorOn == nil ? String(localized: "\(detail) State unknown.") : detail,
                                      isOn: Binding(get: { model.doorOn ?? false }, set: { on in Task { await model.setDoorOn(on) } }))
                    SettingsSegments(options: [(DoorMode.warning, String(localized: "Notification")), (DoorMode.pause, String(localized: "Pause print"))],
                                     selection: Binding(get: { model.doorAction }, set: { action in Task { await model.setDoorAction(action) } }))
                        .padding(.horizontal, Spacing.l).padding(.bottom, Spacing.m)
                }
            }
            .disabled(model.isSending || !idle)
        }
        if model.settings.idleHeating.supported {
            SettingsGroup(footer: String(localized: "This setting can only be changed on the printer for now.")) {
                SettingsToggleRow(title: String(localized: "Heating protection when idle"),
                                  detail: String(localized: "Stops heating automatically after 5 minutes of inactivity."),
                                  isOn: .constant(model.settings.idleHeating.enabled ?? false))
                    .disabled(true)
            }
        }
    }
}
