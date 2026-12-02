import SwiftUI

/// First-run screen: paste the pairing code that the bridge produces (`bridge pair`).
struct PairingView: View {
    /// Follow-up from unpairing, e.g. that the device may still be trusted on the bridge.
    var notice: String?
    let onPaired: (BridgeConfig) -> Void
    @State private var code = ""
    @State private var isChecking = false
    @State private var error: String?

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    VStack(alignment: .leading, spacing: 8) {
                        Image(systemName: "printer.dotmatrix")
                            .font(.largeTitle)
                            .foregroundStyle(.tint)
                        Text("Pair your printer")
                            .font(.title2.weight(.bold))
                        Text("Paste the pairing code from your bridge. It contains the address and the keys; they are only stored in the Keychain of this device.")
                            .font(.subheadline)
                            .foregroundStyle(.secondary)
                    }
                    .padding(.vertical, 8)
                }
                if let notice {
                    Section { StatusBanner(role: .warning, message: notice) }
                }
                Section("Pairing code") {
                    SecureField("Paste the pairing code here", text: $code)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    PasteButton(payloadType: String.self) { strings in
                        if let first = strings.first { code = first }
                    }
                }
                if let error {
                    Section {
                        Label(error, systemImage: "exclamationmark.triangle")
                            .foregroundStyle(.red)
                    }
                }
                Section {
                    Button {
                        Task { await pair() }
                    } label: {
                        HStack {
                            Text("Pair")
                            Spacer()
                            if isChecking { ProgressView() }
                        }
                    }
                    .disabled(code.isEmpty || isChecking)
                }
            }
            .navigationTitle("BB-Printer")
        }
    }

    private func pair() async {
        isChecking = true
        defer { isChecking = false }
        do {
            let config = try BridgeConfig.fromPairingCode(code)
            _ = try await BridgeClient(config: config).info() // proves URL, Access and token all work
            try KeychainStore.save(config)
            error = nil
            onPaired(config)
        } catch {
            self.error = error.localizedDescription
        }
    }
}
