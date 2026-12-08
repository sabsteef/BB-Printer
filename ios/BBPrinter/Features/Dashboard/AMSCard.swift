import SwiftUI

/// Dashboard "Filament" section: the AMS illustration; "Meer" and the slots open the AMS screen.
/// The "Add filament" row stays hidden until the bridge has a filament library.
struct AMSCard: View {
    let ams: AMSStatus
    let activeTray: TrayRef?
    var extruders: [PrinterStatus.Extruder] = []
    var nozzleDiameter: String?
    /// When set, the section links to the AMS control screen.
    var dashboard: DashboardModel?
    @Binding var route: AMSUnitSelection.Route?

    var body: some View {
        VStack(spacing: Spacing.s) {
            SectionHeader(title: String(localized: "Filament"), moreTitle: dashboard == nil ? nil : String(localized: "More")) { route = .init(unitID: nil) }
            VStack(spacing: Spacing.m) {
                AMSScene(ams: ams, activeTray: activeTray, extruders: extruders, nozzleDiameter: nozzleDiameter) { target, content in
                    if dashboard == nil {
                        content
                    } else {
                        // A unit opens full screen; an external spool opens the overview.
                        let unitID = AMSUnitSelection.unitID(for: target, in: ams.units)
                        let externalID: Int? = if case .slot(let ref) = target, ref.amsID >= 254 { ref.amsID } else { nil }
                        Button { route = .init(unitID: unitID, solo: unitID != nil, externalID: externalID) } label: { content }
                            .buttonStyle(.plain)
                    }
                }
            }
            .padding(Spacing.m)
            .pageCard()
        }
    }
}

extension Color {
    /// Parses the printer's RRGGBBAA (or RRGGBB) colour strings.
    init?(rgbaHex: String?) {
        guard let hex = rgbaHex, hex.count == 8 || hex.count == 6, let value = UInt64(hex, radix: 16) else { return nil }
        let rgba = hex.count == 8 ? value : (value << 8 | 0xFF)
        self.init(.sRGB,
                  red: Double((rgba >> 24) & 0xFF) / 255,
                  green: Double((rgba >> 16) & 0xFF) / 255,
                  blue: Double((rgba >> 8) & 0xFF) / 255,
                  opacity: Double(rgba & 0xFF) / 255)
    }
}
