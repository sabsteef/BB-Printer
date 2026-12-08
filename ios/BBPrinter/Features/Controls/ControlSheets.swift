import SwiftUI

/// Bottom sheets of the Device Control screens.
enum ControlSheet: Hashable, Identifiable {
    case temperature(TemperatureTarget), speed, fans, nozzle(Int?)

    var id: String {
        switch self {
        case .temperature(let target): target.id
        case .speed: "speed"
        case .fans: "fans"
        case .nozzle: "nozzle"
        }
    }
}

extension DashboardModel {
    func controlAccess(for status: PrinterStatus) -> ControlAccess {
        ControlAccess(deviceTrusted: session.isTrusted, printerOnline: printerOnline, jobState: status.jobState,
                      homed: status.isHomed, filamentChange: status.filamentChangeActive)
    }
}

private struct ControlSheetsModifier: ViewModifier {
    let dashboard: DashboardModel
    let status: PrinterStatus
    let controls: ControlsModel
    @Binding var sheet: ControlSheet?

    func body(content: Content) -> some View {
        content.sheet(item: $sheet) { current in
            sheetContent(current)
                .presentationCornerRadius(20)
                .presentationDragIndicator(.hidden)
                .presentationDetents(detents(current))
        }
    }

    private func detents(_ sheet: ControlSheet) -> Set<PresentationDetent> {
        switch sheet {
        case .speed: [.height(400)]
        case .fans: [.large]
        case .nozzle: [.fraction(0.72), .large]
        case .temperature: [.fraction(0.7), .large]
        }
    }

    @ViewBuilder private func sheetContent(_ current: ControlSheet) -> some View {
        let access = dashboard.controlAccess(for: status)
        switch current {
        case .temperature(let target): TemperatureSheet(controls: controls, status: status, target: target)
        case .speed: SpeedSheet(controls: controls, status: status, enabled: access.speed)
        case .fans: FanSheet(controls: controls, speeds: status.fans, enabled: access.fans, printing: status.jobState.isActive)
        case .nozzle(let id):
            NozzleSheet(controls: controls, status: status, access: access, initialID: id,
                        editTemperature: { sheet = .temperature(.nozzle($0)) })
        }
    }
}

extension View {
    func controlSheets(dashboard: DashboardModel, status: PrinterStatus, controls: ControlsModel,
                       sheet: Binding<ControlSheet?>) -> some View {
        modifier(ControlSheetsModifier(dashboard: dashboard, status: status, controls: controls, sheet: sheet))
    }
}
