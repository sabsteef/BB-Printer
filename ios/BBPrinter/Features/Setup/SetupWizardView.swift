import SwiftUI

/// Walks a new user through pairing, signing in, the printer and the extras. Each step can be redone later in Settings.
struct SetupWizardView: View {
    @State var model: SetupModel
    let onFinished: (BridgeSession) -> Void

    @State private var sheet: Sheet?
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @AccessibilityFocusState private var titleFocused: Bool

    private enum Sheet: String, Identifiable {
        case printer, ntfy, makerWorld
        var id: String { rawValue }
    }

    var body: some View {
        NavigationStack {
            Form {
                header
                content
                if let error = model.error {
                    Section { StatusBanner(role: .error, message: error) }
                }
            }
            .navigationTitle("BB-Printer")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { toolbar }
            .animation(reduceMotion ? nil : .default, value: model.step)
        }
        .sheet(isPresented: loginShown, onDismiss: { if model.session?.isTrusted == true { model.loginFinished() } }) {
            if let session = model.session { LoginView(session: session) }
        }
        .sheet(item: $sheet) { sheet in
            if let session = model.session {
                switch sheet {
                case .printer: NavigationStack { PrinterSettingsView(model: PrinterSettingsModel(session: session)) }
                case .ntfy: NavigationStack { NtfySettingsView(model: NtfySettingsModel(session: session), session: session) }
                case .makerWorld: ModelsAccountSheet(model: ModelsAccountModel(gateway: SessionModelsGateway(session: session)))
                }
            }
        }
        .task(id: PrinterCheckTrigger(step: model.step, sheetOpen: sheet != nil)) {
            // On arriving at the printer step and after each sheet closes; cancelled when the step is left.
            if model.step == .printer, sheet == nil { await model.checkPrinter() }
        }
        .onChange(of: model.step) { titleFocused = true }
    }

    private struct PrinterCheckTrigger: Equatable {
        let step: SetupModel.Step
        let sheetOpen: Bool
    }

    /// The login sheet follows the session, which also opens it when the bridge no longer trusts this device.
    private var loginShown: Binding<Bool> {
        Binding(get: { model.session?.isPresentingLogin == true }, set: { model.session?.isPresentingLogin = $0 })
    }

    @ToolbarContentBuilder private var toolbar: some ToolbarContent {
        if [.pair, .printer, .extras, .done].contains(model.step) {
            ToolbarItem(placement: .cancellationAction) {
                Button("Back") { model.back() }.disabled(model.isBusy)
            }
        }
    }

    private var header: some View {
        Section {
            VStack(alignment: .leading, spacing: Spacing.s) {
                if let position = model.position {
                    Text("Step \(position) of \(SetupModel.counted.count)")
                        .font(Typography.meta)
                        .foregroundStyle(.secondary)
                    ProgressView(value: Double(position), total: Double(SetupModel.counted.count))
                        .accessibilityHidden(true)
                }
                Image(systemName: symbol)
                    .font(.largeTitle)
                    .foregroundStyle(.tint)
                    .accessibilityHidden(true)
                Text(title)
                    .font(.title2.weight(.bold))
                    .accessibilityAddTraits(.isHeader)
                    .accessibilityFocused($titleFocused)
                Text(explanation)
                    .font(Typography.body)
                    .foregroundStyle(.secondary)
            }
            .padding(.vertical, Spacing.s)
        }
    }

    @ViewBuilder private var content: some View {
        switch model.step {
        case .welcome: welcome
        case .pair: pairing
        case .login: login
        case .printer: printer
        case .extras: extras
        case .done: done
        }
    }

    // MARK: Steps

    @ViewBuilder private var welcome: some View {
        Section { LanguagePicker() }
        if let notice = model.notice {
            Section { StatusBanner(role: .warning, message: notice) }
        }
        if let found = model.found {
            Section {
                StatusBanner(role: .info, message: String(localized: "This device was paired before with \(found.baseURL.host() ?? found.baseURL.absoluteString)."))
                busyButton(String(localized: "Continue with this bridge")) { await model.useFound() }
                if model.foundUnchecked {
                    Button("Continue without checking") { model.useFoundUnchecked() }
                        .frame(minHeight: Size.touchTarget)
                        .disabled(model.isBusy)
                }
                Button(String(localized: "Pair with a new code"), role: .destructive) { model.discardFound() }
                    .frame(minHeight: Size.touchTarget)
                    .disabled(model.isBusy)
            }
        } else {
            Section("What you need") {
                Label("The bridge runs on your server.", systemImage: "server.rack")
                Label("A pairing code from the management page of the bridge.", systemImage: "qrcode")
                Label("An account on the bridge, to control the printer.", systemImage: "person.badge.key")
            }
            Section { Button("Start") { model.start() }.frame(minHeight: Size.touchTarget) }
        }
    }

    @ViewBuilder private var pairing: some View {
        Section("Pairing code") {
            SecureField("Paste the pairing code here", text: $model.code)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
            PasteButton(payloadType: String.self) { strings in
                if let first = strings.first { model.code = first }
            }
        }
        Section { busyButton(String(localized: "Pair"), disabled: model.code.isEmpty) { await model.pair() } }
    }

    @ViewBuilder private var login: some View {
        Section {
            Button("Sign in") { model.session?.requestLogin() }.frame(minHeight: Size.touchTarget)
            Button("Skip, only watch") { model.loginFinished() }.frame(minHeight: Size.touchTarget)
        } footer: {
            Text("You can sign in later in Settings.")
        }
        Section {
            Button("Pair with another bridge", role: .destructive) { model.pairAgain() }
                .frame(minHeight: Size.touchTarget)
        }
    }

    @ViewBuilder private var printer: some View {
        Section {
            if let check = model.printer {
                if check.configured && check.connected {
                    StatusBanner(role: .success, message: String(localized: "The bridge is connected to the printer at \(check.host ?? "")."))
                } else if check.configured {
                    StatusBanner(role: .warning, message: String(localized: "The bridge knows the printer at \(check.host ?? ""), but cannot reach it. Check that the printer is on and in LAN mode."))
                } else {
                    StatusBanner(role: .warning, message: String(localized: "The bridge has no printer yet. Set it up here or on the management page."))
                }
            } else if model.isBusy {
                ProgressView().accessibilityLabel("Checking")
            }
            Button(model.printer?.configured == true ? String(localized: "Change the printer") : String(localized: "Set up the printer")) { sheet = .printer }
                .frame(minHeight: Size.touchTarget)
                .disabled(model.session?.isTrusted != true)
            busyButton(String(localized: "Check again")) { await model.checkPrinter() }
        } footer: {
            if model.session?.isTrusted != true { Text("Sign in to set up the printer from the app.") }
        }
        Section { Button("Next") { model.next() }.frame(minHeight: Size.touchTarget) }
    }

    @ViewBuilder private var extras: some View {
        Section {
            Button { sheet = .ntfy } label: { Label("Push notifications (ntfy)", systemImage: "bell.and.waves.left.and.right") }
            Button { sheet = .makerWorld } label: { Label("MakerWorld account", systemImage: "person.crop.circle") }
        } footer: {
            Text("Both are optional and can be set later in Settings.")
        }
        .disabled(model.session?.isTrusted != true)
        Section { Button("Next") { model.next() }.frame(minHeight: Size.touchTarget) }
    }

    @ViewBuilder private var done: some View {
        Section {
            Button("Open the app") { if let session = model.session { onFinished(session) } }
                .frame(minHeight: Size.touchTarget)
        }
    }

    private func busyButton(_ title: String, disabled: Bool = false, action: @escaping () async -> Void) -> some View {
        Button {
            Task { await action() }
        } label: {
            HStack {
                Text(title)
                Spacer()
                if model.isBusy { ProgressView().accessibilityLabel("Checking") }
            }
            .frame(minHeight: Size.touchTarget)
        }
        .disabled(disabled || model.isBusy)
    }

    // MARK: Texts per step

    private var symbol: String {
        switch model.step {
        case .welcome: "printer.dotmatrix"
        case .pair: "link"
        case .login: "lock.open.display"
        case .printer: "printer"
        case .extras: "bell.badge"
        case .done: "checkmark.seal"
        }
    }

    private var title: String {
        switch model.step {
        case .welcome: String(localized: "Welcome to BB-Printer")
        case .pair: String(localized: "Pair with your bridge")
        case .login: String(localized: "Sign in to control the printer.")
        case .printer: String(localized: "Your printer")
        case .extras: String(localized: "Extras")
        case .done: String(localized: "All set")
        }
    }

    private var explanation: String {
        switch model.step {
        case .welcome: String(localized: "This app talks to your own bridge, which talks to the printer. A few steps and you are ready.")
        case .pair: String(localized: "Paste the pairing code from your bridge. It contains the address and the keys; they are only stored in the Keychain of this device.")
        case .login: String(localized: "You sign in once on this device. After that this device may control the printer; viewing also works without signing in.")
        case .printer: String(localized: "The bridge connects to the printer. Check that it can reach it.")
        case .extras: String(localized: "Notifications on your phone and models from MakerWorld.")
        case .done: String(localized: "Everything can be changed later in Settings.")
        }
    }
}
