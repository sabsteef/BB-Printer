import SwiftUI

/// Print start for one file, in this order: plate, filament mapping, options, checks, start.
struct PrintSheet: View {
    @State private var model: PrintSheetModel
    /// Tells the presenter to open the login sheet once this one is gone.
    let onNeedsLogin: () -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var confirmingStart = false
    @State private var confirmingMismatch = false
    @ScaledMetric private var thumbSize: CGFloat = 96

    init(model: PrintSheetModel, onNeedsLogin: @escaping () -> Void = {}) {
        _model = State(initialValue: model)
        self.onNeedsLogin = onNeedsLogin
    }

    var body: some View {
        NavigationStack {
            content
                .navigationTitle("Start printing")
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) {
                        Button(isSent ? LocalizedStringKey("Done") : LocalizedStringKey("Cancel")) { dismiss() }
                            .disabled(model.isSending)
                    }
                }
        }
        .interactiveDismissDisabled(model.isSending)
        .task { await model.load() }
        .onChange(of: model.needsLogin) { _, needs in
            if needs {
                onNeedsLogin()
                dismiss()
            }
        }
    }

    private var isSent: Bool {
        if case .sent = model.phase { return true }
        return false
    }

    @ViewBuilder private var content: some View {
        switch model.phase {
        case .loading:
            ProgressView("Loading preview...").frame(maxWidth: .infinity, maxHeight: .infinity)
        case .disabled:
            ContentUnavailableView {
                Label("Starting prints is switched off", systemImage: "printer.dotmatrix.fill")
            } description: {
                Text("Starting prints is switched off on the bridge. Switch it on on the bridge to print from the app.")
            }
        case .failed(let message):
            ContentUnavailableView {
                Label("Loading preview failed", systemImage: "exclamationmark.triangle")
            } description: { Text(message) } actions: {
                Button("Try again") { Task { await model.load() } }
            }
        case .sent(let result):
            sent(result)
        case .ready:
            form
        }
    }

    private func sent(_ result: PrintResult) -> some View {
        ContentUnavailableView {
            Label("Print sent", systemImage: "checkmark.circle.fill")
        } description: {
            VStack(spacing: Spacing.s) {
                Text("\(result.subtaskName.isEmpty ? model.file.name : result.subtaskName), plate \(result.plate), was sent to the printer.")
                ForEach(result.warnings, id: \.code) { Text(PrintText.warning($0)).foregroundStyle(StatusRole.warning.foreground) }
            }
        }
    }

    private var form: some View {
        Form {
            if model.printerProblem != nil || model.notice != nil {
                Section {
                    if let problem = model.printerProblem { StatusBanner(role: .error, message: problem) }
                    if let notice = model.notice { StatusBanner(role: .warning, message: notice) }
                }
                .listRowInsets(EdgeInsets())
                .listRowBackground(Color.clear)
            }
            plateSection
            bedTypeSection
            Section("Filament") {
                if model.rows.isEmpty {
                    Text("This plate uses no filament.").foregroundStyle(.secondary)
                }
                ForEach(model.rows) { MappingRow(row: $0, model: model) }
            }
            optionsSection
            overrides
            checkSection
        }
        .safeAreaInset(edge: .bottom) { startBar }
        .disabled(model.isSending)
        .confirmationDialog("Start print?", isPresented: $confirmingStart, titleVisibility: .visible) {
            Button("Start print") { Task { await model.start() } }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text(summary)
        }
        .confirmationDialog("Print with different material?", isPresented: $confirmingMismatch, titleVisibility: .visible) {
            Button("Print with different material anyway", role: .destructive) { model.setAllowMaterialMismatch(true) }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("A spool has a different material than the file expects. That can fail or damage the printer.")
        }
    }

    // MARK: - Sections

    private var plateSection: some View {
        Section(model.meta.plates.count > 1 ? LocalizedStringKey("Plate to print") : LocalizedStringKey("Plate")) {
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: Spacing.m) {
                    ForEach(model.meta.plates) { plateCard($0) }
                }
                .padding(.vertical, Spacing.xs)
            }
        }
    }

    private var bedTypeSection: some View {
        let bound = Bindable(model)
        return Section {
            Picker("Build plate", selection: Binding(
                get: { model.effectiveBedType },
                set: { model.setBedType($0) })) {
                if model.slicedBedType == nil { Text("Unknown, printer decides").tag(PrintBedType?.none) }
                ForEach(model.bedTypes) { type in
                    Text(type == model.slicedBedType ? String(localized: "\(type.name) (sliced)") : type.name).tag(PrintBedType?.some(type))
                }
            }
            .frame(minHeight: Size.touchTarget)
            if model.bedTypeDiffers, let sliced = model.slicedBedType {
                Label("The file was sliced for the \(sliced.name). Another plate can worsen first-layer adhesion or damage the plate.",
                      systemImage: StatusRole.warning.symbol)
                    .font(Typography.meta)
                    .foregroundStyle(StatusRole.warning.foreground)
                Toggle("Print on this plate anyway", isOn: bound.bedTypeMismatchAck)
                    .frame(minHeight: Size.touchTarget)
                    .accessibilityHint("Required to start")
            }
        } header: {
            Text("Build plate")
        } footer: {
            Text(model.slicedBedType.map { String(localized: "Sliced for: \($0.name).") } ?? String(localized: "The file does not say which plate it was sliced for."))
        }
    }

    private func plateCard(_ plate: PlateMeta) -> some View {
        let isSelected = plate.index == model.selectedPlate
        return Button { Task { await model.selectPlate(plate.index) } } label: {
            VStack(alignment: .leading, spacing: Spacing.xs) {
                thumbnail(plate).frame(width: thumbSize, height: thumbSize)
                Text("Plate \(plate.index)").font(Typography.cardTitle)
                if plate.sliced {
                    Label(FilesFormat.duration(seconds: plate.predictionSeconds), systemImage: "clock").font(Typography.meta)
                    Label(FilesFormat.weight(grams: plate.weightGrams), systemImage: "scalemass").font(Typography.meta)
                } else {
                    Text("Not sliced").font(Typography.meta).foregroundStyle(.secondary)
                }
            }
            .padding(Spacing.s)
            .frame(minWidth: thumbSize + 2 * Spacing.s, alignment: .leading)
            .cardBackground(radius: Radius.tile)
            .overlay { RoundedRectangle(cornerRadius: Radius.tile).strokeBorder(isSelected ? Color.accentColor : .clear, lineWidth: 2) }
        }
        .buttonStyle(.plain)
        .disabled(!plate.sliced)
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(isSelected ? [.isButton, .isSelected] : .isButton)
        .accessibilityLabel(plate.sliced
            ? String(localized: "Plate \(plate.index), \(FilesFormat.duration(seconds: plate.predictionSeconds)), \(FilesFormat.weight(grams: plate.weightGrams))")
            : String(localized: "Plate \(plate.index), not sliced"))
    }

    @ViewBuilder private func thumbnail(_ plate: PlateMeta) -> some View {
        Group {
            if let data = model.thumbnails[plate.index], let image = UIImage(data: data) {
                Image(uiImage: image).resizable().scaledToFit()
            } else {
                Image(systemName: "cube.transparent").font(.largeTitle).foregroundStyle(.secondary)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(Palette.cardSurface.color.opacity(0.5), in: .rect(cornerRadius: Radius.chip))
        .accessibilityHidden(true)
    }

    private var optionsSection: some View {
        let bound = Bindable(model)
        return Section("Options") {
            triState("Auto bed leveling", selection: bound.options.bedLeveling)
            triState("Flow Dynamics Calibration", selection: bound.options.flowCalibration)
            triState("Nozzle Offset Calibration", selection: bound.options.nozzleOffsetCalibration)
            Toggle("Vibration calibration", isOn: bound.options.vibrationCalibration)
            Toggle("First layer inspection", isOn: bound.options.firstLayerInspection)
            Toggle("Timelapse", isOn: bound.options.timelapse)
        }
    }

    private func triState(_ title: LocalizedStringKey, selection: Binding<PrintTriState>) -> some View {
        Picker(title, selection: selection) {
            ForEach(PrintTriState.allCases, id: \.self) { Text(Self.name($0)).tag($0) }
        }
    }

    private static func name(_ state: PrintTriState) -> String {
        switch state {
        case .auto: String(localized: "Automatic")
        case .on: String(localized: "On")
        case .off: String(localized: "Off")
        }
    }

    @ViewBuilder private var overrides: some View {
        if model.showsMismatchOverride {
            Section {
                Toggle("Print with different material anyway", isOn: Binding(
                    get: { model.allowMaterialMismatch },
                    set: { on in
                        if on { confirmingMismatch = true } else { model.setAllowMaterialMismatch(false) }
                    }))
            } footer: {
                Text("A spool has a different material than the file. Rather choose a matching spool.")
            }
        }
        if model.showsNozzleAck {
            Section {
                Toggle("Continue without nozzle check", isOn: Bindable(model).nozzleUnverifiedAck)
            } footer: {
                Text(PrintText.reasons["nozzle_unverified"] ?? "")
            }
        }
    }

    private var checkSection: some View {
        Section {
            Toggle("Build plate is empty", isOn: Bindable(model).bedClearConfirmed)
                .frame(minHeight: Size.touchTarget)
                .accessibilityHint("Required to start")
        } header: {
            Text("Check")
        } footer: {
            Text("Check that the build plate is clean and empty and the right plate type is in place. The confirmation applies to this start.")
        }
    }

    private var startBar: some View {
        VStack(spacing: Spacing.xs) {
            Button { confirmingStart = true } label: {
                HStack {
                    if model.isSending { ProgressView().padding(.trailing, Spacing.s) }
                    if model.isSending { Text("Sending...") } else { Text("Start print") }
                }
                .frame(maxWidth: .infinity, minHeight: Size.touchTarget)
            }
            .buttonStyle(.borderedProminent)
            .disabled(!model.canStart)
            if !model.bedClearConfirmed {
                Text("Confirm first that the build plate is empty.").font(Typography.meta).foregroundStyle(.secondary)
            }
        }
        .padding(Spacing.l)
        .background(.bar)
    }

    private var summary: String {
        let plate = model.plate
        let time = plate.map { "\(FilesFormat.duration(seconds: $0.predictionSeconds)), \(FilesFormat.weight(grams: $0.weightGrams))" } ?? ""
        let spools = model.rows.map { row in
            "\(row.filament.type.isEmpty ? String(localized: "Filament \(row.id)") : row.filament.type) → \(model.tray(for: row.tray)?.label ?? "-")"
        }.joined(separator: ", ")
        let head = String(localized: "\(model.file.name), plate \(model.selectedPlate) (\(time)).")
        let bed = model.effectiveBedType.map { String(localized: "Build plate: \($0.name).") }
        return [head, spools + ".", bed].compactMap { $0 }.joined(separator: " ")
    }
}
