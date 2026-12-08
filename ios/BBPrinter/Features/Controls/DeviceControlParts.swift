import SwiftUI

/// Large "Nozzle and extruder" card: left and right nozzle temperatures around a small extruder drawing.
struct NozzleExtruderCard: View {
    let status: PrinterStatus
    let enabled: Bool
    let onTap: () -> Void

    private var left: PrinterStatus.Extruder? { status.extruders.first { $0.id == 1 } }
    private var right: PrinterStatus.Extruder? { status.extruders.first { $0.id == 0 } }
    private var big: Font { .system(size: 24, weight: .bold) }

    var body: some View {
        Button(action: onTap) {
            VStack(alignment: .leading, spacing: 0) {
                HStack {
                    Text("Nozzle and extruder").font(.footnote).foregroundStyle(.secondary)
                    Spacer()
                    Image(systemName: "chevron.right").font(.caption.weight(.semibold)).foregroundStyle(.secondary)
                        .accessibilityHidden(true)
                }
                HStack {
                    if status.extruders.count > 1 {
                        TempReadout(temperature: left?.temperature, numberFont: big, stacked: true).frame(maxWidth: .infinity)
                        ExtruderDrawing(active: true, hot: status.extruders.contains { IllustrationState.isHot($0.temperature) })
                            .frame(width: 90, height: 100)
                        TempReadout(temperature: right?.temperature, numberFont: big, stacked: true).frame(maxWidth: .infinity)
                    } else {
                        TempReadout(temperature: status.extruders.first?.temperature, numberFont: big, stacked: true)
                            .frame(maxWidth: .infinity)
                        ExtruderDrawing(active: true, hot: status.extruders.contains { IllustrationState.isHot($0.temperature) })
                            .frame(width: 90, height: 100)
                        Color.clear.frame(maxWidth: .infinity, maxHeight: 1)
                    }
                }
                .frame(maxHeight: .infinity)
            }
            .padding(Spacing.l)
            .frame(maxWidth: .infinity, minHeight: 158)
            .pageCard()
            .contentShape(.rect(cornerRadius: Radius.tile))
        }
        .buttonStyle(.plain)
        .disabled(!enabled)
        .opacity(enabled ? 1 : 0.55)
    }
}

/// "Motion  XYZ" tile; pushes the XYZ page.
struct MotionTile: View {
    let enabled: Bool
    let onTap: () -> Void

    var body: some View {
        Button(action: onTap) {
            ControlTile(title: "Motion") { TileValue(text: "XYZ") }
        }
        .buttonStyle(.plain)
        .disabled(!enabled)
        .opacity(enabled ? 1 : 0.55)
    }
}

/// "Light  On" tile with a toggle. Switching off during a print asks first.
struct LightTile: View {
    let model: DashboardModel
    let status: PrinterStatus
    @State private var confirmingOff = false

    private var available: Bool {
        ControlsAvailability(deviceTrusted: model.session.isTrusted, printerOnline: model.printerOnline,
                             hasPendingCommand: model.pendingCommand != nil,
                             jobState: status.jobState, hasLightState: status.chamberLightOn != nil).light
    }

    var body: some View {
        let on = status.chamberLightOn ?? false
        ControlTile(title: "Light", showsChevron: false) {
            HStack {
                TileValue(text: on ? String(localized: "On") : String(localized: "Off"))
                Spacer()
                Toggle("Light", isOn: Binding(get: { on }, set: { new in
                    if !new && status.jobState.isActive { confirmingOff = true } else { set(new) }
                }))
                .labelsHidden().tint(Palette.accent.color)
                .disabled(!available)
            }
        }
        .opacity(available ? 1 : 0.55)
        .confirmationDialog("Turn light off during print?", isPresented: $confirmingOff, titleVisibility: .visible) {
            Button("Turn off anyway", role: .destructive) { set(false) }
        } message: {
            Text("Without light the camera is less useful for watching the print.")
        }
    }

    private func set(_ on: Bool) { Task { await model.send(.chamberLight(on: on)) } }
}
