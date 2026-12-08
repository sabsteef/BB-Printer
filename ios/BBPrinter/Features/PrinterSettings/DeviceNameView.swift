import SwiftUI

/// "Apparaatnaam": one input card, Save in the bar. The name is a label kept on this device.
struct DeviceNameView: View {
    @AppStorage(DeviceName.storageKey) private var stored = DeviceName.fallback
    @State private var draft = ""
    @Environment(\.dismiss) private var dismiss

    private var cleaned: String? { DeviceName.sanitized(draft) }
    private var canSave: Bool { cleaned != nil && cleaned != stored }

    var body: some View {
        SettingsPage {
            SettingsGroup(footer: String(localized: "The name is only stored on this device and changes nothing on the printer.")) {
                TextField("Printer name", text: $draft)
                    .font(.body)
                    .submitLabel(.done)
                    .onSubmit(save)
                    .padding(.horizontal, Spacing.l)
                    .frame(minHeight: 52)
                    .onChange(of: draft) { _, new in if new.count > DeviceName.maxLength { draft = String(new.prefix(DeviceName.maxLength)) } }
            }
        }
        .navigationTitle("Device name")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Save", action: save).disabled(!canSave) } }
        .onAppear { draft = stored }
    }

    private func save() {
        guard let cleaned else { return }
        stored = cleaned
        dismiss()
    }
}
