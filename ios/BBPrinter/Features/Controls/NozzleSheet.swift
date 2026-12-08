import SwiftUI

/// Nozzle & Extruder: left/right chips, extruder drawing with retract/extrude buttons, nozzle temperature and type.
/// Feed and retract (10 mm) keep the bridge rules: active extruder only, hot enough, printer idle.
struct NozzleSheet: View {
    let controls: ControlsModel
    let status: PrinterStatus
    let access: ControlAccess
    let initialID: Int?
    let editTemperature: (Int) -> Void
    @State private var chosen: Int?

    private var dual: Bool { status.extruders.count > 1 }
    private var activeID: Int { status.extruders.first(where: \.isActive)?.id ?? status.extruders.first?.id ?? 0 }
    private var selectedID: Int { chosen ?? initialID ?? activeID }
    private var extruder: PrinterStatus.Extruder? { status.extruders.first { $0.id == selectedID } }
    private var side: String { dual ? (selectedID == 0 ? String(localized: "Right") : String(localized: "Left")) : String(localized: "Nozzle") }
    private var state: MotionState { MotionState(status: status, access: access) }

    private var block: ExtrudeBlock? {
        ExtrudeBlock.evaluate(state: state, extruder: extruder, side: side, material: extruder.flatMap(status.loadedMaterial(of:)))
    }

    var body: some View {
        VStack(spacing: 0) {
            SheetHeader(title: "Nozzle and extruder")
            ScrollView {
                VStack(alignment: .leading, spacing: Spacing.l) {
                    if dual {
                        HStack(spacing: Spacing.s) {
                            chip("Left", id: 1)
                            chip("Right (Aux)", id: 0)
                        }
                    }
                    HStack(alignment: .top, spacing: Spacing.l) {
                        ExtruderDrawing(active: extruder?.isActive ?? true,
                                        hot: extruder.map { IllustrationState.isHot($0.temperature) } ?? false)
                            .frame(maxWidth: .infinity).frame(height: 190)
                        extruderPanel
                    }
                    if let block { Text(block.text).font(.footnote).foregroundStyle(.secondary) }
                    ControlOutcomeBanner(outcome: controls.outcome)
                    label("Nozzle temperature")
                    Button { editTemperature(selectedID) } label: {
                        HStack {
                            Text(extruder.map { "\(Int($0.temperature.current.rounded()))°C" } ?? "–").font(.body)
                            if let goal = extruder?.temperature.target {
                                Text("/\(Int(goal.rounded()))°C").foregroundStyle(.secondary)
                            }
                            Spacer()
                            Image(systemName: "chevron.right").font(.caption.weight(.semibold)).foregroundStyle(.secondary)
                        }
                        .padding(.horizontal, Spacing.l).frame(height: 48)
                        .background(Palette.fill.color, in: .rect(cornerRadius: Radius.chip))
                        .foregroundStyle(.primary)
                    }
                    .buttonStyle(.plain)
                    .disabled(!access.temperature)
                    label("Nozzle type")
                    Text(status.nozzleDiameter.map { "\($0) mm" } ?? String(localized: "Unknown"))
                        .foregroundStyle(.tertiary)
                        .padding(.horizontal, Spacing.l).frame(maxWidth: .infinity, minHeight: 48, alignment: .leading)
                        .background(Palette.fill.color, in: .rect(cornerRadius: Radius.chip))
                    Text("Change the nozzle settings on the printer.").font(.footnote).foregroundStyle(.secondary)
                }
                .padding(Spacing.l)
            }
        }
        .background(Palette.surface.color)
        .onAppear { controls.clearOutcome() }
    }

    private var extruderPanel: some View {
        VStack(spacing: Spacing.l) {
            Text("Extruder").font(.subheadline)
            arrow("arrowtriangle.up.fill", "Retract 10 mm", .out)
            Spacer(minLength: 0)
            arrow("arrowtriangle.down.fill", "Feed 10 mm", .in)
        }
        .padding(.vertical, Spacing.m)
        .frame(width: 112, height: 190)
        .background(Palette.fill.color, in: .rect(cornerRadius: Radius.chip))
    }

    private func arrow(_ symbol: String, _ label: LocalizedStringKey, _ direction: ExtrudeDirection) -> some View {
        Button { Task { await controls.send(ControlAction.Extrude(extruder: selectedID, direction: direction)) } } label: {
            Image(systemName: symbol).font(.title2).foregroundStyle(.primary)
                .frame(width: 52, height: 52)
                .background(Palette.surface.color.opacity(0.6), in: .rect(cornerRadius: Radius.chip))
        }
        .buttonStyle(.plain)
        .disabled(block != nil || controls.isBusy)
        .opacity(block != nil ? 0.4 : 1)
        .accessibilityLabel(label)
    }

    private func label(_ text: LocalizedStringKey) -> some View { Text(text).font(.subheadline) }

    private func chip(_ title: LocalizedStringKey, id: Int) -> some View {
        let selected = selectedID == id
        return Button { chosen = id } label: {
            Text(title).font(.subheadline)
                .foregroundStyle(selected ? Palette.accent.color : Color.secondary)
                .padding(.horizontal, 14).frame(minHeight: 36)
                .background(selected ? Palette.accentTint.color : Palette.fill.color, in: .rect(cornerRadius: Radius.chip))
                .overlay { if selected { RoundedRectangle(cornerRadius: Radius.chip).strokeBorder(Palette.accent.color, lineWidth: 1) } }
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(selected ? .isSelected : [])
    }
}
