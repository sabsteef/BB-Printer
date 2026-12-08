import SwiftUI

/// The gear page of a printer: grouped cards with the printer's own settings pages.
struct DeviceSettingsView: View {
    let dashboard: DashboardModel
    /// Unpairs this app from the bridge (same flow as in the app settings). The row is hidden without it.
    var onUnpair: (() async -> Void)?
    @State private var options: PrinterOptionsModel
    @State private var confirmingUnpair = false
    @State private var isUnpairing = false
    @AppStorage(DeviceName.storageKey) private var deviceName = DeviceName.fallback
    @Environment(\.unpairAction) private var environmentUnpair

    init(dashboard: DashboardModel, onUnpair: (() async -> Void)? = nil) {
        self.init(dashboard: dashboard, onUnpair: onUnpair,
                  options: PrinterOptionsModel(gateway: SessionExtrasGateway(session: dashboard.session)))
    }

    init(dashboard: DashboardModel, onUnpair: (() async -> Void)?, options: PrinterOptionsModel) {
        self.dashboard = dashboard
        self.onUnpair = onUnpair
        _options = State(initialValue: options)
    }

    private var session: BridgeSession { dashboard.session }
    private var unpair: (() async -> Void)? { onUnpair ?? environmentUnpair }
    private var showsCalibration: Bool { options.phase == .loaded && !options.visibleCalibrations.isEmpty }

    var body: some View {
        SettingsPage {
            SettingsGroup {
                SettingsLink(title: String(localized: "Machine assistant")) { AlertsRootView(session: session, dashboard: dashboard) }
                if showsCalibration {
                    SettingsLink(title: String(localized: "Calibration")) { CalibrationView(model: options, dashboard: dashboard) }
                }
                SettingsLink(title: String(localized: "AMS settings")) { AMSSettingsView(dashboard: dashboard) }
                SettingsLink(title: String(localized: "Print options")) { PrintOptionsView(model: options, dashboard: dashboard) }
                SettingsLink(title: String(localized: "Safety options")) { SafetyOptionsView(dashboard: dashboard) }
                SettingsLink(title: String(localized: "Liveview settings")) { LiveviewSettingsView(dashboard: dashboard) }
            }
            SettingsGroup {
                SettingsLink(title: String(localized: "Files")) { FilesRootView(session: session) }
            }
            SettingsGroup {
                SettingsLink(title: String(localized: "Device name"), value: deviceName) { DeviceNameView() }
                SettingsLink(title: String(localized: "Firmware version")) { FirmwareView(session: session) }
            }
            if unpair != nil {
                SettingsGroup {
                    Button { confirmingUnpair = true } label: {
                        SettingsRowLabel(title: String(localized: "Unpair printer"), role: .destructive, showsChevron: false)
                    }
                    .buttonStyle(.plain)
                    .disabled(isUnpairing)
                }
            }
        }
        .navigationTitle("Printer settings")
        .navigationBarTitleDisplayMode(.inline)
        .task { await options.load() }
        .alert("Warning", isPresented: $confirmingUnpair) {
            Button("Cancel", role: .cancel) {}
            Button("Unpair", role: .destructive) {
                guard let unpair else { return }
                isUnpairing = true
                Task { await unpair() }
            }
        } message: {
            Text("Are you sure you want to unpair \(deviceName)? This device is revoked on the bridge and its keys are removed from this device. You need the pairing code to pair again.")
        }
    }
}

/// How an unpair request reaches settings pages that are pushed from different tabs.
private struct UnpairActionKey: EnvironmentKey {
    static let defaultValue: (() async -> Void)? = nil
}

extension EnvironmentValues {
    var unpairAction: (() async -> Void)? {
        get { self[UnpairActionKey.self] }
        set { self[UnpairActionKey.self] = newValue }
    }
}

enum DeviceName {
    static let storageKey = "deviceDisplayName"
    /// Until the user names it, the printer is shown by its model.
    static let fallback = "H2D"

    /// The name shown everywhere (Devices header, Live Activity); read from the same storage as the settings.
    static var current: String {
        UserDefaults.standard.string(forKey: storageKey).flatMap(sanitized) ?? fallback
    }
    static let maxLength = 40

    /// Trimmed and capped; nil when nothing is left, so the caller can refuse to save.
    static func sanitized(_ raw: String) -> String? {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : String(trimmed.prefix(maxLength))
    }
}
