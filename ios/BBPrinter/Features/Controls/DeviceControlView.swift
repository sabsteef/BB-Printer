import SwiftUI

/// Device Control page: drawing with temperature pills and the tile grid (speed, light, nozzle, bed, chamber, fans, XYZ).
struct DeviceControlView: View {
    let model: DashboardModel
    @State private var controls: ControlsModel
    @State private var sheet: ControlSheet?
    @State private var showsMotion = false

    init(model: DashboardModel) {
        self.model = model
        _controls = State(initialValue: ControlsModel(session: model.session))
    }

    var body: some View {
        ScrollView {
            if let status = model.status {
                content(status)
            } else {
                ProgressView().padding(.top, 48)
            }
        }
        .pageStyle()
        .navigationTitle("Device control")
        .navigationBarTitleDisplayMode(.inline)
        .navigationDestination(isPresented: $showsMotion) {
            if let status = model.status { MotionPage(dashboard: model, status: status, controls: controls) }
        }
        .modifier(OptionalSheets(model: model, controls: controls, sheet: $sheet))
    }

    private func content(_ status: PrinterStatus) -> some View {
        let access = model.controlAccess(for: status)
        let enabled = access.temperature
        return VStack(spacing: Spacing.m) {
            PrinterMedia(status: status, onTap: { sheet = $0 }).padding(.horizontal, -Spacing.l)
            if status.filamentChangeActive {
                StatusBanner(role: .warning, message: "Filament change in progress. Temperature, fans and motion are blocked.")
            }
            HStack(spacing: Spacing.m) {
                tile("Speed", enabled: access.temperature) { sheet = .speed } value: { TileValue(text: status.speedLevel?.title ?? "–") }
                LightTile(model: model, status: status)
            }
            NozzleExtruderCard(status: status, enabled: enabled) { sheet = .nozzle(nil) }
            HStack(spacing: Spacing.m) {
                tile("Heated bed", enabled: enabled) { sheet = .temperature(.bed) } value: {
                    VStack(alignment: .leading, spacing: 2) {
                        TempReadout(temperature: status.bed, numberFont: .body.weight(.semibold))
                        if let plate = status.plate {
                            Text(plate.title).font(.caption).foregroundStyle(.secondary).lineLimit(2)
                        }
                    }
                }
                if status.hasChamberHeater || status.chamber != nil {
                    tile("Chamber", enabled: enabled && status.hasChamberHeater) { sheet = .temperature(.chamber) } value: {
                        TempReadout(temperature: status.chamber, numberFont: .body.weight(.semibold))
                    }
                }
            }
            HStack(spacing: Spacing.m) {
                tile("Fans", enabled: access.fans) { sheet = .fans } value: {
                    TileValue(text: Self.fansText(status.fans))
                }
                MotionTile(enabled: model.session.isTrusted && model.printerOnline) { showsMotion = true }
            }
            if !model.session.isTrusted {
                Button { model.session.requestLogin() } label: {
                    Label("Log in to control", systemImage: "lock").font(.subheadline)
                        .frame(maxWidth: .infinity, minHeight: Size.touchTarget, alignment: .leading)
                }
            }
        }
        .padding(.horizontal, Spacing.l)
        .padding(.bottom, Spacing.xl)
    }

    private func tile<V: View>(_ title: String, enabled: Bool, action: @escaping () -> Void,
                               @ViewBuilder value: () -> V) -> some View {
        Button(action: action) { ControlTile(title: title, value: value) }
            .buttonStyle(.plain)
            .disabled(!enabled)
            .opacity(enabled ? 1 : 0.55)
    }

    /// "0 fans on" / "1 fan on".
    static func fansText(_ fans: PrinterStatus.FanSpeeds) -> String {
        let on = [fans.part, fans.aux, fans.chamber].compactMap { $0 }.filter { $0 > 0 }.count
        return String(localized: "\(on) fans on")
    }
}

/// Attaches the control sheets with the current status (nothing while the status is still unknown).
struct OptionalSheets: ViewModifier {
    let model: DashboardModel
    let controls: ControlsModel
    @Binding var sheet: ControlSheet?

    func body(content: Content) -> some View {
        if let status = model.status {
            content.controlSheets(dashboard: model, status: status, controls: controls, sheet: $sheet)
        } else {
            content
        }
    }
}
