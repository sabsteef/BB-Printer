import Foundation
import Observation

/// One filament of the chosen plate and the spool it will be fed from.
struct MappingRowState: Identifiable, Equatable {
    let filament: FilamentMeta
    var tray: TrayKey?
    /// The spool the bridge suggested; a colour warning only applies while the choice is unchanged.
    var suggested: TrayKey?
    var id: Int { filament.id }
}

/// State of the print start sheet: preview, mapping, options and the guarded start.
@Observable
final class PrintSheetModel: Identifiable {
    enum Phase: Equatable {
        case loading
        case ready
        /// The bridge has print start switched off.
        case disabled
        case failed(String)
        case sent(PrintResult)
    }

    /// A preview token is refetched this long before the bridge would refuse it.
    static let tokenMargin: TimeInterval = 15

    let file: PrinterFile
    let directory: FileDirectory
    let meta: FileMeta
    let thumbnails: [Int: Data]
    private let gateway: any PrintGateway
    private let now: () -> Date
    private let makeKey: () -> String

    private(set) var phase: Phase = .loading
    private(set) var selectedPlate: Int
    private(set) var rows: [MappingRowState] = []
    private(set) var trays: [PrintTray] = []
    private(set) var previewWarnings: [PrintWarning] = []
    private(set) var printerProblem: String?
    private(set) var isSending = false
    private(set) var notice: String?
    private(set) var needsLogin = false
    /// Set by a bridge refusal: the user may then choose to go on despite it.
    private(set) var mismatchRefused = false
    private(set) var nozzleRefused = false

    var options = PrintOptions()
    var bedClearConfirmed = false
    var allowMaterialMismatch = false
    var nozzleUnverifiedAck = false
    /// The user's plate choice; nil keeps the type the file was sliced for.
    private(set) var chosenBedType: PrintBedType?
    var bedTypeMismatchAck = false

    private var preview: PrintPreview?
    private var previewFetchedAt = Date.distantPast
    private var attempt: (key: String, request: PrintStartRequest)?

    init(file: PrinterFile, directory: FileDirectory, meta: FileMeta, initialPlate: Int, thumbnails: [Int: Data] = [:],
         gateway: any PrintGateway, now: @escaping () -> Date = Date.init,
         makeKey: @escaping () -> String = { UUID().uuidString }) {
        self.file = file
        self.directory = directory
        self.meta = meta
        self.selectedPlate = initialPlate
        self.thumbnails = thumbnails
        self.gateway = gateway
        self.now = now
        self.makeKey = makeKey
    }

    // MARK: - Derived

    var plate: PlateMeta? { meta.plates.first { $0.index == selectedPlate } }

    func tray(for key: TrayKey?) -> PrintTray? { key.flatMap { key in trays.first { $0.key == key } } }

    func options(for row: MappingRowState) -> [(tray: PrintTray, block: TrayBlock?)] {
        let taken = Set(rows.filter { $0.id != row.id }.compactMap(\.tray))
        return trays.map { ($0, PrintRules.block($0, for: row.filament, taken: taken)) }
    }

    func mismatch(_ row: MappingRowState) -> Bool {
        guard let tray = tray(for: row.tray) else { return false }
        return PrintRules.materialMismatch(filament: row.filament.type, tray: tray.material)
    }

    func warnings(for row: MappingRowState) -> [String] {
        var texts: [String] = []
        if row.tray == nil {
            texts.append(PrintRules.needsSpoolText(extruder: row.filament.extruder, trays: trays)
                         ?? String(localized: "Choose a spool for this filament."))
        }
        if previewWarnings.contains(where: { $0.code == "no_match" && $0.filamentID == row.id }) {
            texts.append(PrintText.warning(PrintWarning(code: "no_match")))
        }
        if mismatch(row) { texts.append(PrintText.warning(PrintWarning(code: "material_mismatch"))) }
        let colour = previewWarnings.contains { $0.code == "color_mismatch" && $0.filamentID == row.id }
        let shown = tray(for: row.tray)
        let tooFar = shown.map { PrintRules.colorMismatch(filament: row.filament.color, tray: $0.colorHex) } ?? false
        if tooFar || (colour && row.tray == row.suggested) { texts.append(PrintText.warning(PrintWarning(code: "color_mismatch"))) }
        if PrintRules.extruderName(row.filament.extruder) == nil { texts.append(PrintText.reasons["extruder_unknown"] ?? "") }
        return texts
    }

    /// Plate type the file was sliced for; nil when the file does not say.
    var slicedBedType: PrintBedType? { preview?.bedType }
    var bedTypes: [PrintBedType] { preview?.bedTypes ?? PrintBedType.allCases }
    /// The plate that goes in the request: the choice, else the sliced one.
    var effectiveBedType: PrintBedType? { chosenBedType ?? slicedBedType }
    var bedTypeDiffers: Bool {
        guard let sliced = slicedBedType, let chosen = effectiveBedType else { return false }
        return sliced != chosen
    }

    func setBedType(_ type: PrintBedType?) {
        chosenBedType = type
        bedTypeMismatchAck = false
        attempt = nil
    }

    var hasMismatch: Bool { rows.contains(where: mismatch) }
    var showsMismatchOverride: Bool { hasMismatch || mismatchRefused }
    var showsNozzleAck: Bool { nozzleRefused }
    var allMapped: Bool { !rows.isEmpty && rows.allSatisfy { $0.tray != nil } }
    var isStale: Bool {
        guard let preview else { return true }
        return now() >= previewFetchedAt.addingTimeInterval(Double(preview.expiresInSeconds) - Self.tokenMargin)
    }

    /// Everything the user must have settled before Start enables. The bridge re-checks all of it.
    var canStart: Bool {
        guard phase == .ready, !isSending, preview != nil, bedClearConfirmed, allMapped, printerProblem == nil,
              plate?.sliced == true else { return false }
        if showsMismatchOverride && !allowMaterialMismatch { return false }
        if showsNozzleAck && !nozzleUnverifiedAck { return false }
        if bedTypeDiffers && !bedTypeMismatchAck { return false }
        return true
    }

    var requestForSummary: PrintStartRequest? { preview.map(buildRequest) }

    // MARK: - Loading

    func load() async {
        phase = .loading
        notice = nil
        needsLogin = false
        do {
            let available = try await gateway.call { try await $0.startAvailable() }
            guard available else {
                phase = .disabled
                return
            }
            let snapshot: Snapshot
            do {
                snapshot = try await gateway.call { try await $0.printerSnapshot() }
            } catch {
                throw LoadStep(step: .printerStatus, cause: error)
            }
            let status = PrinterStatus(state: snapshot.state)
            trays = PrintRules.trays(from: status.ams)
            printerProblem = Self.problem(snapshot: snapshot, status: status)
            do {
                try await fetchPreview(resetRows: true)
            } catch {
                throw LoadStep(step: .preview, cause: error)
            }
            phase = .ready
        } catch let step as LoadStep {
            fail(step.cause, step: step.step)
        } catch {
            fail(error, step: nil)
        }
    }

    func selectPlate(_ index: Int) async {
        guard index != selectedPlate, phase == .ready, !isSending else { return }
        let previous = selectedPlate
        selectedPlate = index
        isSending = true
        defer { isSending = false }
        do {
            try await fetchPreview(resetRows: true)
        } catch {
            selectedPlate = previous
            report(error)
        }
    }

    func setTray(_ key: TrayKey?, forFilament id: Int) {
        guard let index = rows.firstIndex(where: { $0.id == id }) else { return }
        rows[index].tray = key
        attempt = nil
    }

    func setAllowMaterialMismatch(_ allowed: Bool) { allowMaterialMismatch = allowed }

    // MARK: - Start

    /// Sends one print start. Does nothing until `canStart`; refetches the preview first when its token is
    /// about to expire (then the bed confirmation is asked again).
    func start() async {
        guard canStart else { return }
        isSending = true
        defer { isSending = false }
        notice = nil
        // A pending attempt (no answer yet) is resent as is: the bridge answers a known key before it looks at the token.
        if attempt == nil && isStale {
            await renewToken(message: PrintText.tokenExpired)
            return
        }
        guard let preview else { return }
        let request = buildRequest(preview)
        // Same body: a retry of this attempt, so the bridge answers from its memory instead of starting twice.
        let key = attempt.flatMap { $0.request == request ? $0.key : nil } ?? makeKey()
        attempt = (key, request)
        do {
            let result = try await gateway.call { try await $0.startPrint(request, idempotencyKey: key) }
            attempt = nil
            phase = .sent(result)
        } catch {
            await handleStartError(error)
        }
    }

    private func buildRequest(_ preview: PrintPreview) -> PrintStartRequest {
        var sent = options
        sent.allowMaterialMismatch = allowMaterialMismatch && showsMismatchOverride
        let mapping = rows.compactMap { row in
            row.tray.map { PrintMapEntry(filamentID: row.id, amsID: $0.amsID, slotID: $0.slotID) }
        }
        return PrintStartRequest(storage: file.storage.rawValue, dir: directory.rawValue, name: file.name,
                                 plate: selectedPlate, mapping: mapping, options: sent,
                                 bedClearConfirmed: bedClearConfirmed, confirmToken: preview.confirmToken,
                                 nozzleUnverifiedAck: nozzleUnverifiedAck && showsNozzleAck,
                                 bedType: effectiveBedType, bedTypeMismatchAck: bedTypeDiffers && bedTypeMismatchAck)
    }

    private func handleStartError(_ error: any Error) async {
        guard let failure = error as? PrintFailure else {
            // No answer: keep the attempt, so a retry reuses the Idempotency-Key.
            if error is URLError { notice = PrintText.outcomeUnknown } else { report(error) }
            return
        }
        switch failure.key {
        case "confirm_token_invalid":
            attempt = nil
            await renewToken(message: PrintText.tokenExpired)
            return
        case "material_mismatch": mismatchRefused = true
        case "nozzle_unverified": nozzleRefused = true
        default: break
        }
        // A busy bridge (503) or limiter (429) did not start anything: the retry keeps its key.
        // A 409 means the first request with this key still runs: waiting and retrying keeps the key too.
        if ![503, 429, 409].contains(failure.status) { attempt = nil }
        notice = PrintText.failureMessage(failure)
    }

    /// Fetches a fresh preview for the same plate and keeps the user's mapping; the old confirmation is void.
    private func renewToken(message: String) async {
        bedClearConfirmed = false
        bedTypeMismatchAck = false
        attempt = nil
        do {
            try await fetchPreview(resetRows: false)
            notice = message
        } catch {
            report(error)
        }
    }

    private func fetchPreview(resetRows: Bool) async throws {
        let plate = selectedPlate
        let result = try await gateway.call { [file, directory] in
            try await $0.preview(storage: file.storage, dir: directory, name: file.name, plate: plate)
        }
        preview = result
        previewFetchedAt = now()
        previewWarnings = result.warnings
        bedClearConfirmed = false
        guard resetRows else { return }
        attempt = nil
        mismatchRefused = false
        nozzleRefused = false
        allowMaterialMismatch = false
        nozzleUnverifiedAck = false
        chosenBedType = nil
        bedTypeMismatchAck = false
        let suggested = Dictionary(result.mapping.map { ($0.filamentID, TrayKey(amsID: $0.amsID, slotID: $0.slotID)) },
                                   uniquingKeysWith: { first, _ in first })
        rows = (self.plate?.filaments ?? []).map {
            MappingRowState(filament: $0, tray: suggested[$0.id], suggested: suggested[$0.id])
        }
    }

    // MARK: - Errors

    private struct LoadStep: Error {
        enum Step {
            case printerStatus, preview

            func failure(_ message: String) -> String {
                switch self {
                case .printerStatus: String(localized: "Loading the printer status failed. \(message)")
                case .preview: String(localized: "Loading the preview failed. \(message)")
                }
            }
        }

        let step: Step
        let cause: any Error
    }

    private func fail(_ error: any Error, step: LoadStep.Step?) {
        if let bridge = error as? BridgeError, bridge.requiresLogin { needsLogin = true }
        if let message = PrintText.message(for: error) {
            phase = .failed(step.map { $0.failure(message) } ?? message)
        }
    }

    /// An error while the sheet stays usable: a notice on top, not a dead end.
    private func report(_ error: any Error) {
        if let bridge = error as? BridgeError, bridge.requiresLogin { needsLogin = true }
        notice = PrintText.message(for: error)
    }

    private static func problem(snapshot: Snapshot, status: PrinterStatus) -> String? {
        if !snapshot.connected { return PrintText.reasons["not_connected"] }
        switch status.jobState {
        case .running, .paused, .preparing: return PrintText.reasons["printer_busy"]
        default: return nil
        }
    }
}
