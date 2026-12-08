import SwiftUI

/// Read-only printer facts. The firmware version comes from the bridge (get_version); LAN mode has no updates.
struct FirmwareView: View {
    let session: BridgeSession
    @State private var printer: PrinterSettings?
    @State private var failed = false
    @State private var firmware: String?
    @State private var infoLoaded = false

    var body: some View {
        SettingsPage {
            SettingsGroup {
                line(String(localized: "Model"), "Bambu Lab H2D")
                line(String(localized: "Serial no."), printer?.serial.map(FirmwareText.maskedSerial) ?? (failed ? String(localized: "Unknown") : String(localized: "Loading...")))
                line(String(localized: "Current firmware"), FirmwareText.version(firmware, loaded: infoLoaded))
            }
            SettingsGroup(footer: String(localized: "Firmware updates are done on the printer itself or in the Bambu software. In LAN mode the app cannot update.")) {
                SettingsRowLabel(title: String(localized: "Update"), value: String(localized: "Not possible"), showsChevron: false).opacity(0.5)
            }
        }
        .navigationTitle("Firmware version")
        .navigationBarTitleDisplayMode(.inline)
        .task {
            do { printer = try await session.call { try await $0.printer() } } catch { failed = true }
            firmware = (try? await session.call { try await $0.info().firmware }) ?? nil
            infoLoaded = true
        }
    }

    private func line(_ title: String, _ value: String) -> some View {
        HStack(alignment: .firstTextBaseline) {
            Text(title).font(.body.weight(.semibold))
            Spacer(minLength: Spacing.m)
            Text(value).font(Typography.body).foregroundStyle(.secondary).multilineTextAlignment(.trailing)
        }
        .padding(.horizontal, Spacing.l).padding(.vertical, Spacing.m)
        .accessibilityElement(children: .combine)
    }
}

nonisolated enum FirmwareText {
    /// The version, or why there is none yet.
    static func version(_ firmware: String?, loaded: Bool) -> String {
        if let firmware, !firmware.isEmpty { return firmware }
        return loaded ? String(localized: "Not reported yet") : String(localized: "Loading...")
    }

    /// Serial numbers identify the owner's printer: show only the last four characters.
    static func maskedSerial(_ serial: String) -> String {
        guard serial.count > 4 else { return String(repeating: "•", count: serial.count) }
        return String(repeating: "•", count: serial.count - 4) + serial.suffix(4)
    }
}
