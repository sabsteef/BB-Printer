import SwiftUI

/// Settings: the MakerWorld access token. It goes to the bridge only and is never shown again.
struct MakerWorldTokenView: View {
    let session: BridgeSession
    @State private var tokenSet: Bool?
    @State private var input = ""
    @State private var message: (text: String, isError: Bool)?
    @State private var isBusy = false

    private var gateway: SessionMakerWorldGateway { SessionMakerWorldGateway(session: session) }

    var body: some View {
        Form {
            Section("Status on the bridge") {
                LabeledContent("Token", value: tokenSet.map { $0 ? String(localized: "Set") : String(localized: "Not set") } ?? String(localized: "Unknown"))
            }
            Section {
                SecureField(tokenSet == true ? LocalizedStringKey("New token (leave empty to keep)") : LocalizedStringKey("Paste token"), text: $input)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                Button("Save on the bridge") { Task { await save(input) } }
                    .disabled(input.isEmpty || isBusy || !session.isTrusted)
                if tokenSet == true {
                    Button("Remove token", role: .destructive) { Task { await save("") } }
                        .disabled(isBusy || !session.isTrusted)
                }
            } footer: {
                Text("The token is stored on the bridge only and is never sent back.")
            }
            Section("How do you get a token?") {
                Text("MakerWorld only lets signed-in users download files. Sign in at makerworld.com in a browser, open the developer tools and copy the value of the \"token\" cookie (the access token of your account). Paste it here. The token expires after some time; replace it with a new one then.")
                    .font(.footnote)
                Text("Use only your own account and respect the MakerWorld terms. This works through unofficial connections and may change.")
                    .font(.footnote)
                    .foregroundStyle(.secondary)
            }
            if !session.isTrusted {
                Section { Label("Sign in to change the token.", systemImage: "lock") }
            }
            if let message {
                Section {
                    Label(message.text, systemImage: message.isError ? "exclamationmark.triangle" : "checkmark.circle")
                        .foregroundStyle(message.isError ? .red : .green)
                }
            }
        }
        .navigationTitle("MakerWorld")
        .task { tokenSet = try? await gateway.call { try await $0.makerWorldSettings() }.tokenSet }
    }

    private func save(_ token: String) async {
        isBusy = true
        defer { isBusy = false }
        do {
            let result = try await gateway.call { try await $0.setMakerWorldToken(token) }
            tokenSet = result.tokenSet
            input = ""
            message = (result.tokenSet ? String(localized: "Token saved.") : String(localized: "Token removed."), false)
        } catch {
            message = (MakerWorldImportModel.message(for: error), true)
        }
    }
}
