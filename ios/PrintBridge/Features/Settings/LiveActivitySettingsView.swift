import SwiftUI
import UniformTypeIdentifiers

/// Sets up the APNs key on the bridge so print progress reaches the lock screen when the app is closed.
struct LiveActivitySettingsView: View {
    @State var model: LiveActivitySettingsModel
    let session: BridgeSession
    @State private var isImporting = false
    @State private var confirmingDelete = false
    @State private var importError: String?

    private static let keyTypes: [UTType] = [UTType(filenameExtension: "p8"), .plainText, .data].compactMap { $0 }

    var body: some View {
        Form {
            Section("Status on the bridge") {
                LabeledContent("Push", value: model.statusText)
                if let bundle = model.status?.bundleID, model.isConfigured {
                    LabeledContent("App ID", value: bundle)
                }
            }
            Section {
                Button {
                    isImporting = true
                } label: {
                    Label(model.keyFileName ?? String(localized: "Choose .p8 key"), systemImage: "key")
                }
                TextField("Key ID (10 characters)", text: $model.keyID)
                TextField("Team ID (10 characters)", text: $model.teamID)
                Picker("Environment", selection: $model.environment) {
                    ForEach(LiveActivitySettingsModel.Environment.allCases) { Text($0.title).tag($0) }
                }
            } header: {
                Text("Apple key")
            } footer: {
                Text("Create the key in Apple Developer > Certificates, IDs & Profiles > Keys > + and enable Apple Push Notifications service (APNs). Download the .p8 file (you can only do this once). Choose Development for an app you install from Xcode, Production for TestFlight or the App Store. The key only goes to the bridge; this app does not keep it.")
            }
            .textInputAutocapitalization(.characters)
            .autocorrectionDisabled()

            if let warning = model.environmentWarning {
                Section { Label(warning, systemImage: "exclamationmark.triangle").foregroundStyle(.orange) }
            }
            if !session.isTrusted {
                Section { Label("Signing in is required to save this.", systemImage: "lock") }
            }
            if let message = importError.map({ ($0, true) }) ?? model.message {
                Section {
                    Label(message.0, systemImage: message.1 ? "exclamationmark.triangle" : "checkmark.circle")
                        .foregroundStyle(message.1 ? .red : .green)
                }
            }
            Section {
                Button("Save to the bridge") { Task { await model.save() } }
                    .disabled(!model.canSave)
                if model.isConfigured {
                    Button("Delete key", role: .destructive) { confirmingDelete = true }
                        .disabled(!session.isTrusted || model.isBusy)
                }
            }
        }
        .navigationTitle("Notifications and Live Activity")
        .navigationBarTitleDisplayMode(.inline)
        .task { await model.load() }
        .fileImporter(isPresented: $isImporting, allowedContentTypes: Self.keyTypes) { result in
            importError = nil
            do { try read(try result.get()) } catch { importError = error.localizedDescription }
        }
        .confirmationDialog("Delete key?", isPresented: $confirmingDelete, titleVisibility: .visible) {
            Button("Delete the key", role: .destructive) { Task { await model.delete() } }
        } message: {
            Text("Without a key the bridge no longer sends Live Activity updates when the app is closed.")
        }
    }

    private func read(_ url: URL) throws {
        let scoped = url.startAccessingSecurityScopedResource()
        defer { if scoped { url.stopAccessingSecurityScopedResource() } }
        let size = (try? url.resourceValues(forKeys: [.fileSizeKey]))?.fileSize ?? 0
        guard size <= LiveActivitySettingsModel.maxKeyBytes else { throw LiveActivitySettingsModel.InputError.tooLarge }
        guard let data = try? Data(contentsOf: url) else { throw LiveActivitySettingsModel.InputError.unreadable }
        try model.importKey(data, fileName: url.lastPathComponent)
    }
}
