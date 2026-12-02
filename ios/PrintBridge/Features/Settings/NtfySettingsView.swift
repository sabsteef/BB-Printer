import SwiftUI

/// Sets up push messages through an ntfy server: where to send, which events, and a test button.
struct NtfySettingsView: View {
    @State var model: NtfySettingsModel
    let session: BridgeSession
    @State private var confirmingDelete = false

    var body: some View {
        Form {
            Section("Status on the bridge") {
                LabeledContent("Push notifications", value: model.statusText)
            }
            Section {
                TextField("Server, e.g. https://ntfy.example.com", text: $model.server)
                    .keyboardType(.URL)
                TextField("Topic", text: $model.topic)
                SecureField(model.tokenSet ? String(localized: "Token (set)") : String(localized: "Token (optional)"), text: $model.tokenInput)
                if model.tokenSet {
                    Button("Remove token", role: .destructive) { Task { await model.removeToken() } }
                        .disabled(!model.canSave)
                }
            } header: {
                Text("Server")
            } footer: {
                Text("The token is only stored on the bridge; leave it empty to keep the current token.")
            }
            .textInputAutocapitalization(.never)
            .autocorrectionDisabled()

            Section("Priority") {
                Picker("Default priority", selection: $model.defaultPriority) {
                    ForEach(NtfySettingsModel.priorities, id: \.value) { Text($0.title).tag($0.value) }
                }
            }
            Section {
                ForEach(NtfySettingsModel.eventRows, id: \.title) { row in
                    Toggle(row.title, isOn: Binding(get: { model.events[keyPath: row.keyPath] },
                                                set: { model.events[keyPath: row.keyPath] = $0 }))
                }
                Toggle("Camera image when finished or failed", isOn: $model.attachSnapshot)
            } header: {
                Text("Notifications")
            } footer: {
                Text("Serious errors and security alerts arrive with high priority.")
            }

            Section("How it works") {
                Text("Install the ntfy app and subscribe to the same server and topic. If you use your own server, set upstream-base-url: https://ntfy.sh in the server configuration, otherwise notifications do not arrive on the iPhone right away.")
                    .font(.footnote)
                    .foregroundStyle(.secondary)
            }

            if !session.isTrusted {
                Section { Label(model.loginHint ?? "", systemImage: "lock") }
            }
            if let message = model.message {
                Section {
                    Label(message.text, systemImage: message.isError ? "exclamationmark.triangle" : "checkmark.circle")
                        .foregroundStyle(message.isError ? .red : .green)
                }
            }
            Section {
                Button("Save to the bridge") { Task { await model.save() } }
                    .disabled(!model.canSave)
                Button("Send test notification") { Task { await model.sendTest() } }
                    .disabled(!model.canTest)
                if model.isConfigured {
                    Button("Turn off push notifications", role: .destructive) { confirmingDelete = true }
                        .disabled(!model.canSave)
                }
            }
        }
        .navigationTitle("Push notifications (ntfy)")
        .navigationBarTitleDisplayMode(.inline)
        .task { await model.load() }
        .confirmationDialog("Turn off push notifications?", isPresented: $confirmingDelete, titleVisibility: .visible) {
            Button("Turn off", role: .destructive) { Task { await model.delete() } }
        } message: {
            Text("Server, topic and token are removed from the bridge.")
        }
    }
}
