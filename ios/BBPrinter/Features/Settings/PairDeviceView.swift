import SwiftUI

/// "Pair a new device": copies the pairing code for another phone, tablet or simulator.
struct PairDeviceView: View {
    @State var model: PairDeviceModel

    var body: some View {
        Form {
            Section {
                Text("Copy the pairing code here and paste it in the app on the other device. With the same Apple account nearby you can paste it there directly.")
            } footer: {
                Text("Treat the code like a password: whoever has it can see the printer, camera, files and history. Revoking a device does not cancel the code. To control the printer, the new device must still sign in.")
            }
            if !model.isTrusted {
                Section { Label("Sign in to pair a new device.", systemImage: "lock") }
            }
            if let message = model.message {
                Section {
                    Label(message.text, systemImage: message.isError ? "exclamationmark.triangle" : "checkmark.circle")
                        .foregroundStyle(message.isError ? .red : .green)
                        .accessibilityLabel(message.isError ? String(localized: "Error: \(message.text)") : message.text)
                }
            }
            Section {
                Button("Copy pairing code") { Task { await model.copyCode() } }
                    .disabled(!model.isTrusted || model.isBusy)
            }
        }
        .overlay { if model.isBusy { ProgressView() } }
        .navigationTitle("Pair a new device")
        .navigationBarTitleDisplayMode(.inline)
    }
}
