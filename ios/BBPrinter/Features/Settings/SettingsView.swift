import SwiftUI

struct SettingsView: View {
    let session: BridgeSession
    let onUnpair: () async -> Void
    @State private var confirmingUnpair = false
    @State private var confirmingLogout = false
    @State private var logoutNote: String?
    @State private var isUnpairing = false
    @State private var showingMakerWorld = false

    private var client: BridgeClient { session.client }

    var body: some View {
        SettingsPage {
            SettingsGroup(header: String(localized: "Account and security"), footer: logoutNote ?? String(localized: "A trusted device may control the printer, including stopping and pausing.")) {
                SettingsRowLabel(title: "Bridge", value: client.config.baseURL.host() ?? client.config.baseURL.absoluteString, showsChevron: false)
                SettingsRowLabel(title: "Cloudflare Access", value: client.config.accessClientID.isEmpty ? String(localized: "Not used") : String(localized: "Active"), showsChevron: false)
                SettingsRowLabel(title: String(localized: "Control"), value: session.isTrusted ? String(localized: "Trusted") : String(localized: "Not signed in"), showsChevron: false)
                if session.isTrusted {
                    Button { confirmingLogout = true } label: { SettingsRowLabel(title: String(localized: "Log out"), role: .destructive, showsChevron: false) }
                        .buttonStyle(.plain)
                } else {
                    Button { session.requestLogin() } label: { SettingsRowLabel(title: String(localized: "Sign in"), showsChevron: false) }
                        .buttonStyle(.plain)
                }
                SettingsLink(title: String(localized: "Change password")) { PasswordView(model: PasswordModel(session: session)) }
                SettingsLink(title: String(localized: "Trusted devices")) { DevicesView(model: DevicesModel(session: session)) }
                SettingsLink(title: String(localized: "Pair a new device")) { PairDeviceView(model: PairDeviceModel(session: session)) }
            }
            SettingsGroup(header: String(localized: "Notifications")) {
                SettingsLink(title: String(localized: "Progress push"), symbol: "bell.badge") {
                    LiveActivitySettingsView(model: LiveActivitySettingsModel(session: session), session: session)
                }
                SettingsLink(title: String(localized: "Push notifications (ntfy)"), symbol: "bell.and.waves.left.and.right") {
                    NtfySettingsView(model: NtfySettingsModel(session: session), session: session)
                }
            }
            SettingsGroup(header: String(localized: "Printing settings")) {
                SettingsLink(title: String(localized: "Printer connection"), symbol: "printer") { PrinterSettingsView(model: PrinterSettingsModel(session: session)) }
                Button { showingMakerWorld = true } label: {
                    SettingsRowLabel(title: String(localized: "MakerWorld account"), symbol: "person.crop.circle")
                }
                .buttonStyle(.plain)
            }
            SettingsGroup(header: String(localized: "App")) {
                LanguagePicker()
            }
            SettingsGroup(header: "Bridge") {
                Button { confirmingUnpair = true } label: {
                    SettingsRowLabel(title: String(localized: "Unpair this app"), role: .destructive, showsChevron: false)
                }
                .buttonStyle(.plain)
                .disabled(isUnpairing)
            }
        }
        .sheet(isPresented: $showingMakerWorld) {
            ModelsAccountSheet(model: ModelsAccountModel(gateway: SessionModelsGateway(session: session)))
        }
        .navigationTitle("Settings")
        .navigationBarTitleDisplayMode(.inline)
        .confirmationDialog("Log out?", isPresented: $confirmingLogout, titleVisibility: .visible) {
            Button("Log out", role: .destructive) { Task { logoutNote = await session.logout() } }
        } message: {
            Text("This device is revoked on the bridge. You can still view, but need to sign in again to control.")
        }
        .confirmationDialog("Unpair app?", isPresented: $confirmingUnpair, titleVisibility: .visible) {
            Button("Unpair", role: .destructive) {
                isUnpairing = true
                Task { await onUnpair() }
            }
        } message: {
            Text("This device is first revoked on the bridge. The keys are removed from this device; you need the pairing code to pair again.")
        }
    }
}
