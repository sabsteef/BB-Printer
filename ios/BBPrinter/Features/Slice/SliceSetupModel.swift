import Foundation
import Observation

/// State of the slice setup screen: plate, build plate, quality, a spool and preset per colour.
@Observable
final class SliceSetupModel {
    /// One colour of the plate and what it will be sliced with.
    struct Row: Identifiable, Equatable {
        /// 1-based filament index in the plate.
        let index: Int
        let colour: SliceColour
        var tray: TrayKey?
        var presetID: String?
        /// True once the user chose the preset: a new spool then keeps it.
        var presetPinned = false
        var id: Int { index }
    }

    enum Phase: Equatable { case loading, ready, failed(String) }

    enum Submission: Equatable {
        case idle
        case sending
        case started(sliceID: String)
        case failed(SliceAdvice)
    }

    let source: SliceSource
    let title: String
    let plates: [SlicePlate]
    private let gateway: any SliceGateway
    private let makeKey: () -> String
    private let plateMemory: PlateMemory
    /// Plate marker the printer's camera reads (`device.plate.cur_id`); nil when it reports none.
    private(set) var plateMarker: String?

    private(set) var phase: Phase = .loading
    private(set) var submission: Submission = .idle
    private(set) var presets = SlicerPresets(presets: [])
    private(set) var trays: [PrintTray] = []
    /// Mounted nozzle in mm; the quality list follows it. nil when the printer does not say.
    private(set) var nozzle: Double?
    private(set) var printerProblem: String?
    private(set) var plate: Int
    private(set) var rows: [Row] = []
    private(set) var processID: String?
    private(set) var bedType: PrintBedType?
    /// Generate support. Off by default, like the slicer's own quality presets.
    private(set) var support = false
    private var attempt: (key: String, request: SliceRequest)?
    /// True once the user chose a plate themselves.
    private var bedPinned = false

    init(source: SliceSource, title: String, plates: [SlicePlate], gateway: any SliceGateway,
         makeKey: @escaping () -> String = { UUID().uuidString }, plateMemory: PlateMemory = .standard) {
        self.source = source
        self.title = title
        self.plates = plates
        self.gateway = gateway
        self.makeKey = makeKey
        self.plateMemory = plateMemory
        plate = plates.first?.index ?? 1
    }

    // MARK: - Derived

    var currentPlate: SlicePlate? { plates.first { $0.index == plate } }
    var processes: [SlicerPreset] { SliceRules.processes(presets, nozzle: nozzle) }
    var bedTypes: [PrintBedType] { presets.bedTypes }
    /// Nozzle the filament presets must be made for: the chosen quality's, else the mounted one.
    var presetNozzle: Double? { processes.first { $0.id == processID }?.nozzle ?? nozzle }
    var nozzleText: String? { nozzle.map { $0.formatted(.number.precision(.fractionLength(0...2))) } }

    func tray(for key: TrayKey?) -> PrintTray? { key.flatMap { key in trays.first { $0.key == key } } }

    func preset(for row: Row) -> SlicerPreset? { row.presetID.flatMap { id in presets.filaments.first { $0.id == id } } }

    /// Spools for a row, each with the reason it cannot be chosen.
    func trayOptions(for row: Row) -> [(tray: PrintTray, block: TrayBlock?)] {
        let taken = Set(rows.filter { $0.id != row.id }.compactMap(\.tray))
        return trays.map { ($0, SliceRules.block($0, colourType: row.colour.type, taken: taken)) }
    }

    /// Presets the user may pick instead of the automatic one.
    func presetOptions(for row: Row) -> [SlicerPreset] {
        SliceRules.overrides(presets, tray: tray(for: row.tray), colourType: row.colour.type, nozzle: presetNozzle)
    }

    /// Why Slice is off, or nil when it can go.
    var disabledReason: String? {
        if !gateway.canControl { return String(localized: "Sign in to start slicing.") }
        if phase != .ready { return String(localized: "Loading the slicer settings.") }
        if let printerProblem { return printerProblem }
        if currentPlate == nil { return String(localized: "Choose a plate.") }
        if rows.count > SliceRules.maxColours {
            return String(localized: "Slicing supports one or two colours for now. This plate has \(rows.count).")
        }
        if processID == nil { return String(localized: "Choose a quality.") }
        if bedType == nil { return String(localized: "Choose a build plate.") }
        if let row = rows.first(where: { $0.tray == nil }) {
            return String(localized: "Choose a spool for filament \(row.index).")
        }
        if let row = rows.first(where: { $0.presetID == nil }) {
            return String(localized: "No filament preset fits the spool for filament \(row.index). Choose a preset.")
        }
        if let bedType, let misfit = rows.compactMap(preset(for:)).first(where: { !$0.fits(bedType) }) {
            return String(localized: "\(misfit.name) cannot be printed on the \(bedType.name). Choose another build plate.")
        }
        if submission == .sending { return String(localized: "Starting.") }
        return nil
    }

    var canSlice: Bool { disabledReason == nil }

    /// Colours of the whole plate (a placeholder when the model names none), used or not.
    private var plateColours: [SliceColour] {
        currentPlate.map { $0.colours.isEmpty ? [SliceColour(type: "", color: nil)] : $0.colours } ?? []
    }

    /// Spools are loaded on one nozzle only while two colours are needed: the slicer may want the other side.
    var oneSideNote: String? {
        guard rows.count >= 2, !trays.isEmpty, SliceRules.loadedSides(trays).count == 1 else { return nil }
        return String(localized: "Loaded spools are only on one nozzle. The slicer picks the nozzle per colour, so it may ask for a spool on the other side.")
    }

    /// The request the current choices produce; nil while something is missing. Filaments the plate does not use
    /// are sent too (the slicer wants every slot) and follow the first required filament.
    var request: SliceRequest? {
        guard let processID, let bedType, currentPlate != nil, !rows.isEmpty, rows.count <= SliceRules.maxColours else { return nil }
        var byIndex: [Int: SliceFilamentChoice] = [:]
        for row in rows {
            guard let key = row.tray, let presetID = row.presetID else { return nil }
            byIndex[row.index] = SliceFilamentChoice(index: row.index, presetID: presetID,
                                                     tray: .init(amsID: key.amsID, slotID: key.slotID))
        }
        guard let first = rows.first.flatMap({ byIndex[$0.index] }) else { return nil }
        let choices = (1...plateColours.count).map { index in
            byIndex[index] ?? SliceFilamentChoice(index: index, presetID: first.presetID, tray: first.tray)
        }
        return SliceRequest(source: source, plate: plate, processID: processID, bedType: bedType, filaments: choices,
                            support: support ? true : nil)
    }

    /// The spool picked per required filament, for the result screen.
    var choices: [(index: Int, tray: TrayKey?)] { rows.map { ($0.index, $0.tray) } }

    // MARK: - Loading

    func load() async {
        phase = .loading
        do {
            let loadedPresets = try await gateway.call { try await $0.slicerPresets() }
            let snapshot = try await gateway.call { try await $0.printerSnapshot() }
            apply(presets: loadedPresets, snapshot: snapshot)
            phase = .ready
        } catch is CancellationError {
            return
        } catch {
            if (error as? BridgeError)?.requiresLogin == true { gateway.requestLogin() }
            phase = .failed(SliceText.message(for: error))
        }
    }

    /// Takes loaded data into the model (also used by tests).
    func apply(presets: SlicerPresets, snapshot: Snapshot) {
        let status = PrinterStatus(state: snapshot.state)
        self.presets = presets
        trays = PrintRules.trays(from: status.ams)
        nozzle = status.nozzleDiameter.flatMap { Double($0) }
        printerProblem = snapshot.connected ? nil : String(localized: "The printer is not connected to the bridge.")
        processID = SliceRules.defaultProcess(in: processes)?.id
        plateMarker = snapshot.state["print"]?["device"]?["plate"]?["cur_id"]?.string
        let remembered = plateMemory.preferred(marker: plateMarker).flatMap { presets.bedTypes.contains($0) ? $0 : nil }
        bedType = remembered ?? SliceRules.defaultBedType(from: presets.bedTypes)
        buildRows()
        fitBed()
    }

    // MARK: - Choices

    func selectPlate(_ index: Int) {
        guard index != plate, plates.contains(where: { $0.index == index }) else { return }
        plate = index
        buildRows()
        changed()
    }

    func setProcess(_ id: String) { processID = id; changed() }
    func setBedType(_ type: PrintBedType) { bedType = type; bedPinned = true; changed() }
    func setSupport(_ on: Bool) { support = on; changed() }

    /// Until the user picks a plate, follow the filaments: switch to the first plate all chosen presets allow.
    private func fitBed() {
        guard !bedPinned else { return }
        let chosen = rows.compactMap(preset(for:))
        if let bedType, chosen.allSatisfy({ $0.fits(bedType) }) { return }
        if let fit = presets.bedTypes.first(where: { bed in chosen.allSatisfy { $0.fits(bed) } }) { bedType = fit }
    }

    func setTray(_ key: TrayKey?, forRow index: Int) {
        guard let position = rows.firstIndex(where: { $0.index == index }) else { return }
        rows[position].tray = key
        if !rows[position].presetPinned {
            rows[position].presetID = SliceRules.autoPreset(tray: tray(for: key), colourType: rows[position].colour.type,
                                                            presets: presets, nozzle: presetNozzle)?.id
        }
        changed()
    }

    func setPreset(_ id: String?, forRow index: Int) {
        guard let position = rows.firstIndex(where: { $0.index == index }) else { return }
        rows[position].presetID = id ?? SliceRules.autoPreset(tray: tray(for: rows[position].tray),
                                                              colourType: rows[position].colour.type, presets: presets,
                                                              nozzle: presetNozzle)?.id
        rows[position].presetPinned = id != nil
        changed()
    }

    private func buildRows() {
        let all = plateColours
        let required = (currentPlate?.requiredIndexes ?? []).filter { $0 <= all.count }
        let colours = required.map { all[$0 - 1] }
        let defaults = SliceRules.defaultTrays(colours: colours, trays: trays)
        rows = colours.enumerated().map { offset, colour in
            let key = defaults[offset]
            return Row(index: required[offset], colour: colour, tray: key,
                       presetID: SliceRules.autoPreset(tray: tray(for: key), colourType: colour.type, presets: presets,
                                                         nozzle: presetNozzle)?.id)
        }
    }

    private func changed() {
        fitBed()
        if case .failed = submission { submission = .idle }
    }

    // MARK: - Slice

    /// Sends the slice request once. The same choices keep one Idempotency-Key, so a retry after a lost answer
    /// cannot start a second job.
    func slice() async {
        guard canSlice, let request else { return }
        let key: String
        if let attempt, attempt.request == request { key = attempt.key } else { key = makeKey() }
        attempt = (key, request)
        submission = .sending
        do {
            let created = try await gateway.call { try await $0.createSlice(request, idempotencyKey: key) }
            submission = .started(sliceID: created.id)
        } catch is CancellationError {
            submission = .idle
        } catch {
            if (error as? BridgeError)?.requiresLogin == true { gateway.requestLogin() }
            submission = .failed(SliceText.advice(for: error))
        }
    }

    /// Learns the build plate once the job ended well: a failed or cancelled slice says nothing about the plate.
    func rememberPlate() {
        guard let bed = attempt?.request.bedType else { return }
        plateMemory.remember(bed, marker: plateMarker)
    }

    /// Back to the form after the job ended, keeping all choices.
    func resetSubmission() { submission = .idle; attempt = nil }
}
