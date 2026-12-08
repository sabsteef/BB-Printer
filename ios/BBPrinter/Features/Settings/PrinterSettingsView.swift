import SwiftUI

/// Sets which printer the bridge talks to. The access code is write-only: the bridge never returns it.
/// Saving needs a test first; a new or changed printer certificate must be confirmed by hand.
struct PrinterSettingsView: View {
    @State var model: PrinterSettingsModel

    var body: some View {
        Form {
            Section {
                TextField("IP address, e.g. 192.168.1.50", text: $model.host)
                    .keyboardType(.numbersAndPunctuation)
                    .accessibilityLabel("IP address of the printer")
                TextField("Serial number", text: $model.serial)
                    .textInputAutocapitalization(.characters)
                    .accessibilityLabel("Serial number")
                SecureField(model.accessCodeSet ? String(localized: "Access code (set, leave empty to keep)") : String(localized: "Access code"),
                            text: $model.accessCode)
                    .textInputAutocapitalization(.never)
                    .accessibilityLabel("Access code")
            } header: {
                Text("Printer")
            } footer: {
                Text("The IP address and access code are on the printer screen under Network. The access code is only stored on the bridge. If you change the code on the printer, enter the new one here and test again.")
            }
            .autocorrectionDisabled()

            if let pending = model.pending { certificateSection(pending) }

            if let hint = model.loginHint {
                Section { Label(hint, systemImage: "lock") }
            }
            if let message = model.message {
                Section {
                    Label(message.text, systemImage: message.isError ? "exclamationmark.triangle" : "checkmark.circle")
                        .foregroundStyle(message.isError ? .red : .green)
                        .accessibilityLabel(message.isError ? String(localized: "Error: \(message.text)") : message.text)
                }
            }

            Section {
                Button("Test connection") { Task { await model.testConnection() } }
                    .disabled(!model.canTest)
                Button("Save and connect") { Task { await model.save() } }
                    .disabled(!model.canSave)
            } footer: {
                if model.isBusy { ProgressView() }
            }
        }
        .navigationTitle("Printer connection")
        .task { await model.load() }
    }

    private func certificateSection(_ pending: PrinterSettingsModel.PendingCertificate) -> some View {
        Section {
            Text(PrinterSettingsModel.formatted(fingerprint: pending.fingerprint))
                .font(.system(.footnote, design: .monospaced))
                .textSelection(.enabled)
                .accessibilityLabel("Fingerprint \(pending.fingerprint.map(String.init).joined(separator: " "))")
            Button("Trust this certificate") { Task { await model.confirmCertificate() } }
                .disabled(model.isBusy)
            Button("Do not trust", role: .cancel) { model.rejectCertificate() }
        } header: {
            Text(pending.state == .mismatch ? LocalizedStringKey("Certificate has changed") : LocalizedStringKey("New certificate"))
        } footer: {
            Text(pending.state == .mismatch
                 ? LocalizedStringKey("This printer shows a different certificate than before. That happens after a factory reset or replacement, but it can also mean someone is impersonating the printer. Only trust it if you expected this.")
                 : LocalizedStringKey("The bridge does not know this printer yet. Only trust the certificate if you are on the printer's network; the access code is only sent afterwards."))
        }
    }
}
