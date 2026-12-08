import SwiftUI

/// "Change password": only for accounts that log in with a bridge password.
struct PasswordView: View {
    @State var model: PasswordModel

    var body: some View {
        Form {
            Section {
                SecureField("Current password", text: $model.current)
                    .textContentType(.password)
                SecureField("New password", text: $model.new)
                    .textContentType(.newPassword)
                SecureField("New password again", text: $model.confirm)
                    .textContentType(.newPassword)
            } footer: {
                Text("At least \(PasswordModel.minLength) characters. A sentence of a few words works well.")
            }
            .textInputAutocapitalization(.never)
            .autocorrectionDisabled()

            Section {
                Toggle("Sign out other devices", isOn: $model.revokeOthers)
            } footer: {
                Text("On: all other devices with this account must sign in again. Useful if you think the password is known.")
            }

            if let hint = model.loginHint {
                Section { Label(hint, systemImage: "lock") }
            }
            if !model.new.isEmpty, let problem = model.problem {
                Section { Label(problem, systemImage: "info.circle").foregroundStyle(.secondary) }
            }
            if let message = model.message {
                Section {
                    Label(message.text, systemImage: message.isError ? "exclamationmark.triangle" : "checkmark.circle")
                        .foregroundStyle(message.isError ? .red : .green)
                        .accessibilityLabel(message.isError ? String(localized: "Error: \(message.text)") : message.text)
                }
            }
            Section {
                Button("Change password") { Task { await model.submit() } }
                    .disabled(!model.canSubmit)
            }
        }
        .navigationTitle("Change password")
        .navigationBarTitleDisplayMode(.inline)
    }
}
