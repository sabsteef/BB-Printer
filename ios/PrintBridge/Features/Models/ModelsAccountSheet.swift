import SwiftUI

/// MakerWorld account: signed in, or asks for e-mail, password and codes. Signs out.
struct ModelsAccountSheet: View {
    @State var model: ModelsAccountModel
    var onChange: () -> Void = {}
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            Form {
                Section("Status on the bridge") {
                    LabeledContent("MakerWorld", value: model.statusText)
                    if model.tokenSet == true {
                        Button("Sign out", role: .destructive) { Task { await model.logout(); onChange() } }
                            .disabled(model.isBusy || !model.gateway.canControl)
                    }
                }
                if model.tokenSet != true { loginSection }
                if !model.gateway.canControl {
                    Section { Label("Sign in to the bridge first to sign in to MakerWorld.", systemImage: "lock") }
                }
                if let message = model.message {
                    Section {
                        Label(message.text, systemImage: message.isError ? "exclamationmark.triangle" : "checkmark.circle")
                            .foregroundStyle(message.isError ? .red : .green)
                    }
                }
                Section {
                    if model.step != .credentials {
                        Button("Back to sign in") { model.backToLogin() }
                    }
                } footer: {
                    Text("Your password goes to the bridge once and is not stored anywhere. Use only your own account and respect the MakerWorld terms. This works through unofficial connections and may change.")
                }
            }
            .navigationTitle("MakerWorld account")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Close sheet") { dismiss() } } }
            .task { await model.loadStatus() }
        }
        .onDisappear { model.clearSecrets() }
        .interactiveDismissDisabled(model.isBusy)
    }

    @ViewBuilder private var loginSection: some View {
        Section {
            TextField("Email address", text: $model.account)
                .textContentType(.username)
                .keyboardType(.emailAddress)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .disabled(model.step != .credentials)
            SecureField("Password", text: $model.password)
                .textContentType(.password)
                .disabled(model.step == .authenticatorCode)
            if model.step != .credentials {
                TextField(model.step == .emailCode ? LocalizedStringKey("Code from your email") : LocalizedStringKey("Code from your authenticator app"), text: $model.code)
                    .textContentType(.oneTimeCode)
                    .keyboardType(.numberPad)
                    .accessibilityLabel(model.step == .emailCode ? Text("Email code") : Text("Authenticator code"))
            }
            Button {
                Task { await model.submit(); onChange() }
            } label: {
                HStack { if model.isBusy { ProgressView() }; Text(model.step == .credentials ? LocalizedStringKey("Sign in") : LocalizedStringKey("Confirm")) }
            }
            .disabled(!model.canSubmit)
        } header: { Text("Sign in to MakerWorld") }
    }

}
