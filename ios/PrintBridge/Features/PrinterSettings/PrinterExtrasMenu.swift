import SwiftUI

/// The gear on the dashboard: printer settings, timelapse and print history.
private enum ExtrasDestination: String, Identifiable, Hashable {
    case settings, timelapse, history
    var id: String { rawValue }
}

private struct PrinterExtrasModifier: ViewModifier {
    let dashboard: DashboardModel
    @State private var destination: ExtrasDestination?

    func body(content: Content) -> some View {
        content
            .toolbar {
                ToolbarItem(placement: .primaryAction) {
                    Menu {
                        Button("Printer settings", systemImage: "slider.horizontal.3") { destination = .settings }
                        Button("Timelapse", systemImage: "film") { destination = .timelapse }
                        Button("Print history", systemImage: "clock.arrow.circlepath") { destination = .history }
                    } label: {
                        Label("Printer options", systemImage: "gearshape")
                    }
                }
            }
            .navigationDestination(item: $destination) { destination in
                switch destination {
                case .settings: DeviceSettingsView(dashboard: dashboard)
                case .timelapse: TimelapseView(session: dashboard.session)
                case .history: HistoryView(session: dashboard.session)
                }
            }
    }
}

extension View {
    func printerExtras(dashboard: DashboardModel) -> some View { modifier(PrinterExtrasModifier(dashboard: dashboard)) }
}
