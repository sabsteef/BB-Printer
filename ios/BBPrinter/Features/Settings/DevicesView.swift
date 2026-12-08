import SwiftUI

/// "Devices": everything that may control the printer, with a way to cut one off.
struct DevicesView: View {
    @State var model: DevicesModel
    @State private var pendingRevoke: BridgeDevice?

    var body: some View {
        List {
            if !model.isTrusted {
                Section { Label("Sign in to manage devices.", systemImage: "lock") }
            }
            if let message = model.message {
                Section {
                    Label(message.text, systemImage: message.isError ? "exclamationmark.triangle" : "checkmark.circle")
                        .foregroundStyle(message.isError ? .red : .green)
                }
            }
            Section {
                ForEach(model.devices) { device in
                    row(device)
                }
            } footer: {
                Text("A revoked device can no longer control the printer and must sign in again.")
            }
        }
        .navigationTitle("Trusted devices")
        .navigationBarTitleDisplayMode(.inline)
        .overlay { if model.isBusy { ProgressView() } }
        .refreshable { await model.load() }
        .task { await model.load() }
        .confirmationDialog(pendingRevoke.map { String(localized: "Revoke \($0.name)?") } ?? "", isPresented: Binding(
            get: { pendingRevoke != nil }, set: { if !$0 { pendingRevoke = nil } }), titleVisibility: .visible) {
            if let device = pendingRevoke {
                Button(revokeTitle(device), role: .destructive) { Task { await model.revoke(device) } }
            }
        } message: {
            if let device = pendingRevoke { Text(DevicesModel.confirmationText(for: device)) }
        }
    }

    private func row(_ device: BridgeDevice) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack {
                Text(device.name).font(.headline)
                if device.current { Text("This device").font(.caption).foregroundStyle(.secondary) }
            }
            Text("\(device.methodText) · last seen \(device.lastSeen.formatted(.relative(presentation: .named)))")
                .font(.footnote).foregroundStyle(.secondary)
            Text("Paired on \(device.created.formatted(date: .abbreviated, time: .omitted))")
                .font(.footnote).foregroundStyle(.secondary)
        }
        .accessibilityElement(children: .combine)
        .swipeActions {
            Button(revokeTitle(device), role: .destructive) { pendingRevoke = device }
                .disabled(!model.isTrusted)
        }
        .accessibilityAction(named: revokeTitle(device)) { pendingRevoke = device }
    }

    private func revokeTitle(_ device: BridgeDevice) -> LocalizedStringKey {
        device.current ? "Log out" : "Revoke"
    }
}
