import SwiftUI

/// AMS control: per unit the slots, environment and drying, plus load and unload. With `solo` it shows one unit
/// full width (opened by tapping that unit); without, both nozzle sides with tabs.
struct AMSDetailView: View {
    let dashboard: DashboardModel
    /// The one unit drawn full width; nil for the overview.
    let soloUnitID: Int?
    @State private var soloRoute: AMSUnitSelection.Route?
    @State private var control: AMSControlModel
    @State private var dryingUnit: AMSStatus.Unit?
    @State private var editingSpool: AMSSlotRef?
    @State private var pending: Operation?
    @State private var selectedUnitID: Int?
    @State private var selectedSlot: AMSSlotRef?
    /// What each half of the scene draws (reported by the scene).
    @State private var shown: AMSSceneTabs.Shown?

    /// External spool to show on its side when the overview opens (254 left, 255 right).
    private let initialExternalID: Int?

    init(dashboard: DashboardModel, initialUnitID: Int? = nil, solo: Bool = false, externalID: Int? = nil) {
        self.dashboard = dashboard
        initialExternalID = externalID
        _selectedSlot = State(initialValue: externalID.map { AMSSlotRef(amsID: $0, slot: 0) })
        soloUnitID = solo ? initialUnitID : nil
        _selectedUnitID = State(initialValue: initialUnitID)
        _control = State(initialValue: AMSControlModel(session: dashboard.session))
    }

    private enum Operation: Identifiable, Equatable {
        case load(amsID: Int, slotID: Int, extruder: Int?, title: String)
        case unload(amsID: Int, extruder: Int?, title: String)
        case stopDrying(amsID: Int, name: String)

        var id: String {
            switch self {
            case .load(let ams, let slot, _, _): "load-\(ams)-\(slot)"
            case .unload(let ams, _, _): "unload-\(ams)"
            case .stopDrying(let ams, _): "stop-\(ams)"
            }
        }

        var title: String {
            switch self {
            case .load(_, _, _, let title): title
            case .unload(_, _, let title): title
            case .stopDrying(_, let name): String(localized: "Stop drying \(name)?")
            }
        }

        var message: String {
            switch self {
            case .load: String(localized: "The printer heats the nozzle and feeds in the filament.")
            case .unload: String(localized: "The printer heats the nozzle and retracts the filament.")
            case .stopDrying: String(localized: "The AMS stops drying.")
            }
        }

        var confirmLabel: String {
            switch self {
            case .load: String(localized: "Load")
            case .unload: String(localized: "Unload")
            case .stopDrying: String(localized: "Stop drying")
            }
        }
    }

    private var ams: AMSStatus? { dashboard.status?.ams }
    private var jobState: PrinterStatus.JobState { dashboard.status?.jobState ?? .idle }
    private var available: AMSAvailability {
        AMSAvailability(deviceTrusted: dashboard.session.isTrusted, printerOnline: dashboard.printerOnline,
                        isBusy: control.isBusy, jobState: jobState)
    }

    var body: some View {
        ScrollView {
            VStack(spacing: Spacing.l) {
                notices
                if let soloUnitID, let ams, !ams.units.contains(where: { $0.id == soloUnitID }) {
                    ContentUnavailableView("No AMS found", systemImage: "shippingbox",
                                           description: Text("The printer no longer reports this AMS."))
                } else if let ams, !(ams.units.isEmpty && ams.externalSpools.isEmpty) {
                    Card {
                        VStack(alignment: .leading, spacing: Spacing.m) {
                            AMSScene(ams: soloUnitID.map { ams.only(unitID: $0) } ?? ams, activeTray: dashboard.status?.activeTray,
                                     extruders: dashboard.status?.extruders ?? [],
                                     nozzleDiameter: dashboard.status?.nozzleDiameter, isLarge: true, isSolo: soloUnitID != nil,
                                     selectedUnitID: selectedUnitID, selectedExternalID: initialExternalID,
                                     selectedSlot: visibleSelection(ams),
                                     onShownChange: { shownChanged($0, ams: ams) },
                                     onSelectTab: { _, item in if case .unit(let id) = item { selectedUnitID = id } }) { target, content in
                                sceneTarget(target, content: content, ams: ams)
                            }
                            unitPicker(ams)
                            if let ref = visibleSelection(ams), let spool = AMSSpoolSelection.spool(ref, in: ams) {
                                SpoolInfoRow(name: AMSSpoolSelection.name(ref, in: ams), spool: spool,
                                             calibration: SpoolCalibration.of(spool, extruder: AMSSpoolSelection.extruder(for: ref, in: ams),
                                                                              nozzleDiameter: dashboard.status?.nozzleDiameter.flatMap(Double.init),
                                                                              table: dashboard.status?.calibrations ?? []),
                                             catalog: SpoolSettingLimits.catalog(control.filaments))
                            }
                            actionRow(ams)
                        }
                    }
                } else if dashboard.status == nil {
                    ProgressView("Connecting to the bridge…").padding(.top, 32)
                } else {
                    ContentUnavailableView("No AMS found", systemImage: "shippingbox",
                                           description: Text("The printer reports no AMS or external spool."))
                }
            }
            .padding()
            .motionSafe(value: control.outcome)
        }
        .task { await control.loadFilaments() }
        .navigationTitle(soloTitle)
        .navigationBarTitleDisplayMode(.inline)
        .navigationDestination(item: $soloRoute) { AMSDetailView(dashboard: dashboard, initialUnitID: $0.unitID, solo: true) }
        .sheet(item: $dryingUnit) { unit in
            DryingSheet(unit: unit, title: AMSNaming.title(for: unit, in: ams?.units ?? []), isBusy: control.isBusy) { filament, temp, hours in
                await control.startDrying(amsID: unit.id, filament: filament, tempC: temp, hours: hours)
            }
        }
        .sheet(item: $editingSpool) { ref in
            SpoolSettingSheet(ref: ref, title: ams.map { AMSSpoolSelection.name(ref, in: $0) } ?? "",
                              spool: ams.flatMap { AMSSpoolSelection.spool(ref, in: $0) }, presets: control.filaments, isBusy: control.isBusy,
                              failure: control.outcome.flatMap { if case .failed(let text) = $0 { text } else { nil } }) {
                await control.setSlot($0)
            }
        }
        .confirmationDialog(pending?.title ?? "", isPresented: Binding(get: { pending != nil }, set: { if !$0 { pending = nil } }),
                            titleVisibility: .visible, presenting: pending) { operation in
            Button(operation.confirmLabel) { run(operation) }
        } message: { Text($0.message) }
    }

    @ViewBuilder private var notices: some View {
        if !dashboard.session.isTrusted {
            Button { dashboard.session.requestLogin() } label: {
                Label("Log in to control", systemImage: "lock")
                    .frame(maxWidth: .infinity, minHeight: Size.touchTarget, alignment: .leading)
            }
            .accessibilityHint("Opens the login screen")
        }
        if !dashboard.printerOnline, dashboard.status != nil {
            StatusBanner(role: .warning, message: String(localized: "Printer offline. Controlling is only possible once the printer is connected again."))
        }
        if jobState.isActive, jobState != .paused {
            StatusBanner(role: .info, message: String(localized: "You cannot load filament or dry during a print. Stopping the dryer is always possible."))
        }
        switch control.outcome {
        case .sent(let text): StatusBanner(role: .success, message: text)
        case .failed(let text): StatusBanner(role: .error, message: text)
        case nil: EmptyView()
        }
    }

    private var soloTitle: String {
        guard let soloUnitID, let units = ams?.units, let unit = units.first(where: { $0.id == soloUnitID }) else {
            return String(localized: "Filament")
        }
        return AMSNaming.title(for: unit, in: units)
    }

    /// Unit the card and highlight follow: the picked one while drawn, else a drawn one; nil when only Ext is drawn.
    private func currentUnitID(_ ams: AMSStatus) -> Int? {
        if let soloUnitID { return soloUnitID }
        return AMSSceneTabs.visibleUnitID(preferred: selectedUnitID, shown: shown ?? defaultShown(ams))
    }

    private func defaultShown(_ ams: AMSStatus) -> AMSSceneTabs.Shown {
        let extruders = dashboard.status?.extruders ?? []
        return Dictionary(uniqueKeysWithValues: AMSSceneTabs.sides(dual: isDual).map {
            ($0, AMSSceneTabs.defaultItem(side: $0, in: ams, extruders: extruders, dual: isDual))
        })
    }

    /// The selected spool, only while it is drawn: Load/Unload never act on a hidden spool.
    private func visibleSelection(_ ams: AMSStatus) -> AMSSlotRef? {
        if let soloUnitID {
            guard let ref = AMSSpoolSelection.resolve(selectedSlot, in: ams), ref.amsID == soloUnitID else { return nil }
            return ref
        }
        guard let ref = AMSSpoolSelection.resolve(selectedSlot, in: ams),
              AMSSceneTabs.isShown(ref, in: shown ?? defaultShown(ams), ams: ams, dual: isDual) else { return nil }
        return ref
    }

    private func shownChanged(_ items: AMSSceneTabs.Shown, ams: AMSStatus) {
        shown = items
        guard soloUnitID == nil else { return }
        if let ref = selectedSlot, !AMSSceneTabs.isShown(ref, in: items, ams: ams, dual: isDual) { selectedSlot = nil }
    }

    private var isDual: Bool { (dashboard.status?.extruders.count ?? 0) >= 2 }

    /// The selected unit's environment and drying state (units are picked with the scene's tab chips).
    @ViewBuilder
    private func unitPicker(_ ams: AMSStatus) -> some View {
        if let id = currentUnitID(ams), let unit = ams.units.first(where: { $0.id == id }) {
            VStack(alignment: .leading, spacing: Spacing.xs) {
                Text(verbatim: "\(AMSNaming.title(for: unit, in: ams.units)) · \(AMSVisual.caption(unit, dual: isDual))").font(Typography.cardTitle)
                Text([AMSVisual.humidityText(unit).map { String(localized: "Humidity \($0)") },
                      unit.temperature.map { "\($0.formatted(.number.precision(.fractionLength(0)))) °C" },
                      AMSVisual.dryingText(unit)].compactMap { $0 }.joined(separator: " · "))
                    .font(.footnote).foregroundStyle(.secondary)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .accessibilityElement(children: .combine)
        }
    }

    @ViewBuilder
    private func sceneTarget(_ target: AMSSceneTarget, content: AnyView, ams: AMSStatus) -> some View {
        switch target {
        case .unit(let unitID):
            if soloUnitID == nil {
                // The housing opens this unit full screen.
                Button {
                    selectedUnitID = unitID
                    soloRoute = .init(unitID: unitID, solo: true)
                } label: { content }.buttonStyle(.plain)
            } else {
                content
            }
        case .slot(let ref):
            // A plain Button: tapping selects the spool (and its unit). Load/unload act on the selection.
            Button {
                selectedSlot = ref
                if ref.amsID < 254 { selectedUnitID = ref.amsID }
            } label: { content }
                .buttonStyle(.plain)
        case .humidity(let unitID):
            if let unit = ams.units.first(where: { $0.id == unitID }), DryingLimits(unit: unit).isDryingCapable {
                Menu { dryingItems(unit, in: ams) } label: { content }.buttonStyle(.plain)
                    .simultaneousGesture(TapGesture().onEnded { selectedUnitID = unitID })
            } else {
                content
            }
        }
    }

    @ViewBuilder
    private func dryingItems(_ unit: AMSStatus.Unit, in ams: AMSStatus) -> some View {
        let title = AMSNaming.title(for: unit, in: ams.units)
        // dry_time is 0 while cooling down, so "drying" cannot be read from it: stop is always offered.
        if unit.dryingMinutesLeft == nil {
            Button("Start drying…", systemImage: "sun.max") { dryingUnit = unit }.disabled(!available.dryStart)
        }
        Button("Stop drying", systemImage: "stop.circle") { pending = .stopDrying(amsID: unit.id, name: title) }
            .disabled(!available.dryStop)
    }

    /// Drying (left); Unload and Load (right) act on the selected spool. When the labels do not fit next to each other,
    /// the icons go first, then Drying moves above the spool buttons, then every button gets its own line, so a label is
    /// never cut off.
    private func actionRow(_ ams: AMSStatus) -> some View {
        ViewThatFits(in: .horizontal) {
            HStack(spacing: Spacing.s) { dryingMenu(ams); Spacer(minLength: 0); spoolButtons(ams) }
            HStack(spacing: Spacing.s) { dryingMenu(ams); Spacer(minLength: 0); spoolButtons(ams) }.labelStyle(.titleOnly)
            VStack(alignment: .leading, spacing: Spacing.s) {
                dryingMenu(ams)
                HStack(spacing: Spacing.s) { spoolButtons(ams) }
            }
            .labelStyle(.titleOnly)
            VStack(alignment: .leading, spacing: Spacing.s) { dryingMenu(ams); spoolButtons(ams) }
        }
    }

    @ViewBuilder
    private func dryingMenu(_ ams: AMSStatus) -> some View {
        let capable = ams.units.filter { DryingLimits(unit: $0).isDryingCapable && $0.id == currentUnitID(ams) }
        if !capable.isEmpty {
            Menu {
                ForEach(capable) { unit in dryingItems(unit, in: ams) }
            } label: {
                Label("Drying", systemImage: "sun.max").lineLimit(1).frame(minHeight: Size.touchTarget)
            }
            .buttonStyle(.bordered)
        }
    }

    @ViewBuilder
    private func spoolButtons(_ ams: AMSStatus) -> some View {
        let selection = visibleSelection(ams)
        if AMSSpoolSelection.canEdit(selection, in: ams) {
            Button { control.clearOutcome(); editingSpool = selection } label: {
                Label("Edit", systemImage: "pencil").lineLimit(1).frame(minHeight: Size.touchTarget)
            }
            .buttonStyle(.bordered)
            .disabled(!available.slotSet)
            .accessibilityLabel(Text("Edit spool \(selection.map { AMSSpoolSelection.name($0, in: ams) } ?? "")"))
        }
        Button {
            if let selection {
                pending = .unload(amsID: selection.amsID, extruder: AMSSpoolSelection.extruder(for: selection, in: ams),
                                  title: AMSSpoolSelection.unloadTitle(selection, in: ams))
            }
        } label: { Label(AMSSpoolSelection.unloadLabel(selection, in: ams), systemImage: "arrow.up.to.line").lineLimit(1).frame(minHeight: Size.touchTarget) }
            .buttonStyle(.bordered)
            .disabled(!available.filament || !AMSSpoolSelection.canUnload(selection, in: ams))
        Button {
            if let selection, AMSSpoolSelection.canLoad(selection, in: ams) {
                pending = .load(amsID: selection.amsID, slotID: selection.slot, extruder: AMSSpoolSelection.extruder(for: selection, in: ams),
                                title: AMSSpoolSelection.loadTitle(selection, in: ams))
            }
        } label: { Label(AMSSpoolSelection.loadLabel(selection, in: ams), systemImage: "arrow.down.to.line").lineLimit(1).frame(minHeight: Size.touchTarget) }
            .buttonStyle(.bordered)
            .disabled(!available.filament || !AMSSpoolSelection.canLoad(selection, in: ams))
    }

    private func run(_ operation: Operation) {
        Task {
            switch operation {
            case .load(let ams, let slot, let extruder, _): await control.load(amsID: ams, slotID: slot, extruder: extruder)
            case .unload(let ams, let extruder, _): await control.unload(amsID: ams, extruder: extruder)
            case .stopDrying(let ams, _): await control.stopDrying(amsID: ams)
            }
        }
    }
}
