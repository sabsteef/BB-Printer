import SwiftUI

/// Slice setup in this order: plate, printer and build plate, quality, filament per colour, summary.
struct SliceSetupView: View {
    let model: SliceSetupModel

    var body: some View {
        Group {
            switch model.phase {
            case .loading:
                ProgressView("Loading slicer settings...").frame(maxWidth: .infinity, maxHeight: .infinity)
            case .failed(let message):
                ContentUnavailableView {
                    Label("Loading slicer settings failed", systemImage: "exclamationmark.triangle")
                } description: { Text(message) } actions: {
                    Button("Try again") { Task { await model.load() } }
                }
            case .ready:
                form
            }
        }
        .task { if model.phase == .loading { await model.load() } }
    }

    private var form: some View {
        Form {
            if model.plates.count > 1 { plateSection }
            printerSection
            qualitySection
            supportSection
            filamentSection
            summarySection
        }
        .safeAreaInset(edge: .bottom) { sliceBar }
        .disabled(model.submission == .sending)
    }

    // MARK: - Sections

    private var plateSection: some View {
        Section("Plate") {
            Picker("Plate to slice", selection: Binding(get: { model.plate }, set: { model.selectPlate($0) })) {
                ForEach(model.plates) { Text("Plate \($0.index)").tag($0.index) }
            }
            .pickerStyle(.menu)
        }
    }

    private var printerSection: some View {
        Section {
            LabeledContent("Printer", value: "H2D")
            LabeledContent("Nozzle") {
                if let text = model.nozzleText { Text("\(text) mm") } else { Text("Unknown").foregroundStyle(.secondary) }
            }
            Picker("Build plate", selection: Binding(get: { model.bedType }, set: { if let type = $0 { model.setBedType(type) } })) {
                ForEach(model.bedTypes) { Text(verbatim: $0.name).tag(Optional($0)) }
            }
            .pickerStyle(.menu)
        } header: {
            Text("Printer")
        } footer: {
            Text("The nozzle is read from the printer. Change the nozzle on the printer to slice for another size.")
        }
    }

    private var qualitySection: some View {
        Section("Quality") {
            if model.processes.isEmpty {
                Text("No quality is available for this nozzle.").foregroundStyle(.secondary)
            }
            ForEach(model.processes) { process in
                Button { model.setProcess(process.id) } label: {
                    HStack {
                        VStack(alignment: .leading, spacing: Spacing.xxs) {
                            Text(verbatim: process.name).font(Typography.cardTitle).foregroundStyle(.primary)
                            if let layer = process.layerHeight {
                                Text("\(layer.formatted(.number.precision(.fractionLength(0...2)))) mm layers")
                                    .font(Typography.meta).foregroundStyle(.secondary)
                            }
                        }
                        Spacer()
                        if model.processID == process.id { Image(systemName: "checkmark").foregroundStyle(.tint).accessibilityHidden(true) }
                    }
                    .frame(minHeight: Size.touchTarget)
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(model.processID == process.id ? [.isButton, .isSelected] : .isButton)
            }
        }
    }

    private var supportSection: some View {
        Section {
            Toggle("Support", isOn: Binding(get: { model.support }, set: { model.setSupport($0) }))
                .frame(minHeight: Size.touchTarget)
        } footer: {
            Text("Turn on for parts that overhang or hang in the air; without support they may fail. The slicer uses tree support, which is easy to remove.")
        }
    }

    private var filamentSection: some View {
        Section {
            ForEach(model.rows) { SliceColourRow(row: $0, model: model) }
        } header: {
            Text("Filament")
        } footer: {
            VStack(alignment: .leading, spacing: Spacing.xs) {
                Text("The preset follows the spool. You can choose another one of the same material.")
                Text("The slicer picks the nozzle for each colour. After slicing, this sheet shows which side each colour needs a spool on.")
                if let note = model.oneSideNote {
                    Label(note, systemImage: StatusRole.warning.symbol).foregroundStyle(StatusRole.warning.foreground)
                }
            }
        }
    }

    private var summarySection: some View {
        Section("Summary") {
            if let request = model.request {
                Text(summary(request)).font(Typography.body)
            } else {
                Text("Complete the choices above.").foregroundStyle(.secondary)
            }
        }
    }

    private func summary(_ request: SliceRequest) -> String {
        let quality = model.processes.first { $0.id == request.processID }?.name ?? ""
        let colours = String(localized: "\(request.filaments.count) colours")
        let parts = [model.title, quality, request.bedType.name, colours] + (request.support == true ? [String(localized: "with support")] : [])
        return parts.joined(separator: " · ")
    }

    private var sliceBar: some View {
        VStack(spacing: Spacing.xs) {
            if case .failed(let advice) = model.submission {
                StatusBanner(role: .error, message: advice.text)
            } else if let reason = model.disabledReason {
                Text(reason).font(Typography.meta).foregroundStyle(.secondary).multilineTextAlignment(.center)
            }
            Button { Task { await model.slice() } } label: {
                Label(model.submission == .sending ? LocalizedStringKey("Starting...") : LocalizedStringKey("Slice"), systemImage: "scissors")
                    .frame(maxWidth: .infinity, minHeight: Size.touchTarget)
            }
            .buttonStyle(.borderedProminent)
            .disabled(!model.canSlice)
        }
        .padding(Spacing.l)
        .background(.bar)
    }
}

/// One colour of the plate, the spool chosen for it and the preset that goes with the spool.
struct SliceColourRow: View {
    let row: SliceSetupModel.Row
    let model: SliceSetupModel

    var body: some View {
        VStack(alignment: .leading, spacing: Spacing.s) {
            HStack(spacing: Spacing.m) {
                swatch(ModelProfileRow.color(row.colour.color))
                VStack(alignment: .leading, spacing: Spacing.xxs) {
                    (row.colour.type.isEmpty ? Text("Filament \(row.index)") : Text(verbatim: row.colour.type)).font(Typography.cardTitle)
                    Text("Filament \(row.index)").font(Typography.meta).foregroundStyle(.secondary)
                }
                Spacer(minLength: Spacing.s)
                Image(systemName: "arrow.right").foregroundStyle(.secondary).accessibilityHidden(true)
                spoolMenu
            }
            presetMenu
            if let tray = model.tray(for: row.tray), tray.isExternal == false, PrintRules.isTPUFamily(row.colour.type) {
                Label(TrayBlock.tpuOnlyRightExternal.text, systemImage: StatusRole.warning.symbol)
                    .font(Typography.meta).foregroundStyle(StatusRole.warning.foreground)
            }
        }
        .accessibilityElement(children: .contain)
    }

    private var spoolMenu: some View {
        Menu {
            ForEach(model.trayOptions(for: row), id: \.tray.key) { option in
                Button { model.setTray(option.tray.key, forRow: row.index) } label: {
                    let title = optionTitle(option.tray, block: option.block)
                    if row.tray == option.tray.key { Label(title, systemImage: "checkmark") } else { Text(title) }
                }
                .disabled(option.block != nil)
            }
        } label: {
            HStack(spacing: Spacing.s) {
                if let tray = model.tray(for: row.tray) {
                    swatch(Color(rgbaHex: tray.colorHex) ?? .clear)
                    VStack(alignment: .trailing, spacing: Spacing.xxs) {
                        Text(verbatim: tray.label).font(Typography.cardTitle)
                        Text(verbatim: [tray.filamentName(catalog: catalog), SliceRules.sideName(tray).map { String(localized: "\($0) nozzle") }]
                            .compactMap { $0 }.joined(separator: " · "))
                            .font(Typography.meta).foregroundStyle(.secondary)
                    }
                } else {
                    Text("Choose spool").font(Typography.cardTitle)
                }
                Image(systemName: "chevron.up.chevron.down").font(.caption).foregroundStyle(.secondary).accessibilityHidden(true)
            }
            .frame(minHeight: Size.touchTarget)
        }
        .accessibilityLabel(spoken)
        .accessibilityHint("Opens the list of spools")
    }

    private var presetMenu: some View {
        let options = model.presetOptions(for: row)
        return Menu {
            Button { model.setPreset(nil, forRow: row.index) } label: {
                if !row.presetPinned { Label("Automatic", systemImage: "checkmark") } else { Text("Automatic") }
            }
            ForEach(options) { preset in
                Button { model.setPreset(preset.id, forRow: row.index) } label: {
                    if row.presetPinned && row.presetID == preset.id { Label(preset.name, systemImage: "checkmark") } else { Text(verbatim: preset.name) }
                }
            }
        } label: {
            HStack {
                Text("Preset").foregroundStyle(.secondary)
                Spacer()
                if let preset = model.preset(for: row) { Text(verbatim: preset.name) } else { Text("None").foregroundStyle(.secondary) }
                Image(systemName: "chevron.up.chevron.down").font(.caption).foregroundStyle(.secondary).accessibilityHidden(true)
            }
            .font(Typography.body)
            .frame(minHeight: Size.touchTarget)
        }
        .disabled(options.isEmpty)
    }

    /// Filament id -> profile name from the slicer presets, to name spools without a chip.
    private var catalog: [String: String] { SpoolSettingLimits.catalog(model.presets.filaments) }

    private func optionTitle(_ tray: PrintTray, block: TrayBlock?) -> String {
        var parts = [tray.label]
        if let name = tray.filamentName(catalog: catalog) { parts.append(name) }
        if let colour = tray.colourName { parts.append(colour) }
        if let side = SliceRules.sideName(tray) { parts.append(String(localized: "\(side) nozzle")) }
        if let block { parts.append(block.text) }
        return parts.joined(separator: " · ")
    }

    private var spoken: String {
        let filament = row.colour.type.isEmpty ? String(localized: "Filament \(row.index)") : row.colour.type
        guard let tray = model.tray(for: row.tray) else { return String(localized: "\(filament), no spool chosen") }
        let side = SliceRules.sideName(tray).map { String(localized: ", \($0) nozzle") } ?? ""
        return String(localized: "\(filament), spool \(tray.label)\(side)")
    }

    private func swatch(_ color: Color) -> some View {
        Circle().fill(color)
            .overlay(Circle().strokeBorder(.secondary.opacity(0.5), lineWidth: 1))
            .frame(width: 24, height: 24)
            .accessibilityHidden(true)
    }
}
