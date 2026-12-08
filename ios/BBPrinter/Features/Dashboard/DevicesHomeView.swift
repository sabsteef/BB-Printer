import SwiftUI

/// The Devices tab: header, media card, task card, device control and filament.
struct DevicesHomeView: View {
    @AppStorage(DeviceName.storageKey) private var deviceName = DeviceName.fallback
    let model: DashboardModel
    @Binding var pendingRoute: DeviceRoute?
    var onUnpair: (() async -> Void)?
    @State private var route: DeviceRoute?
    @State private var amsRoute: AMSUnitSelection.Route?
    @State private var controls: ControlsModel
    @State private var sheet: ControlSheet?
    @State private var showsMotion = false

    init(model: DashboardModel, pendingRoute: Binding<DeviceRoute?> = .constant(nil), onUnpair: (() async -> Void)? = nil) {
        self.model = model
        self.onUnpair = onUnpair
        _pendingRoute = pendingRoute
        _controls = State(initialValue: ControlsModel(session: model.session))
    }

    private var headerStatus: DeviceHeaderStatus {
        DeviceHeaderStatus(connection: model.connection, printerOnline: model.printerOnline, jobState: model.status?.jobState)
    }

    var body: some View {
        VStack(spacing: Spacing.m) {
            DeviceHeader(name: DeviceName.sanitized(deviceName) ?? DeviceName.fallback, status: headerStatus) { route = .settings }
            ScrollView {
                VStack(spacing: Spacing.l) {
                    banners
                    MediaCard(model: model, status: model.status) { sheet = $0 }
                    if let status = model.status {
                        TaskCard(model: model, status: status) { route = .files }
                            .padding(.horizontal, Spacing.l)
                        controlSection(status).padding(.horizontal, Spacing.l)
                        if !status.ams.units.isEmpty || !status.ams.externalSpools.isEmpty {
                            AMSCard(ams: status.ams, activeTray: status.activeTray, extruders: status.extruders,
                                    nozzleDiameter: status.nozzleDiameter, dashboard: model, route: $amsRoute)
                                .padding(.horizontal, Spacing.l)
                        }
                    } else if model.connection == .connecting {
                        ProgressView("Connecting to the bridge…").padding(.top, 32)
                    }
                }
                .padding(.bottom, Spacing.xl)
                .motionSafe(value: model.status)
            }
        }
        .pageStyle()
        .toolbar(.hidden, for: .navigationBar)
        .navigationDestination(item: $route) { destination in
            switch destination {
            case .settings: DeviceSettingsView(dashboard: model, onUnpair: onUnpair)
            case .files: FilesRootView(session: model.session)
            case .alerts: AlertsRootView(session: model.session, dashboard: model)
            case .control: DeviceControlView(model: model)
            case .motion, .ams: EmptyView()
            }
        }
        .navigationDestination(item: $amsRoute) { AMSDetailView(dashboard: model, initialUnitID: $0.unitID, solo: $0.solo, externalID: $0.externalID) }
        .navigationDestination(isPresented: $showsMotion) {
            if let status = model.status { MotionPage(dashboard: model, status: status, controls: controls) }
        }
        .modifier(OptionalSheets(model: model, controls: controls, sheet: $sheet))
        .onChange(of: pendingRoute, initial: true) { _, new in
            guard let new else { return }
            route = new
            pendingRoute = nil
        }
        .alert("Command failed", isPresented: Binding(
            get: { model.commandError != nil },
            set: { if !$0 { model.commandError = nil } }
        )) {
            Button("OK", role: .cancel) {}
        } message: {
            Text(model.commandError ?? "")
        }
    }

    @ViewBuilder private var banners: some View {
        VStack(spacing: Spacing.s) {
            switch model.connection {
            case .offline(let reason): StatusBanner(role: .error, message: reason)
            case .live where !model.printerOnline: StatusBanner(role: .warning, message: String(localized: "Bridge reachable, printer offline."))
            default: EmptyView()
            }
            if !model.problems.isEmpty { ProblemsCard(problems: model.problems) }
        }
        .padding(.horizontal, model.problems.isEmpty && model.printerOnline && model.connection == .live ? 0 : Spacing.l)
    }

    private func controlSection(_ status: PrinterStatus) -> some View {
        let access = model.controlAccess(for: status)
        return VStack(spacing: Spacing.m) {
            SectionHeader(title: String(localized: "Device controls"), moreTitle: String(localized: "More")) { route = .control }
            NozzleExtruderCard(status: status, enabled: access.temperature) { sheet = .nozzle(nil) }
            HStack(spacing: Spacing.m) {
                MotionTile(enabled: model.session.isTrusted && model.printerOnline) { showsMotion = true }
                LightTile(model: model, status: status)
            }
        }
    }
}
