import Foundation
import Observation

/// Sends AMS actions through the session and keeps the outcome text for the screen.
@Observable
final class AMSControlModel {
    enum Outcome: Equatable {
        case sent(String)
        case failed(String)
    }

    private(set) var isBusy = false
    private(set) var outcome: Outcome?
    private let session: BridgeSession

    init(session: BridgeSession) {
        self.session = session
    }

    func clearOutcome() { outcome = nil }

    /// The slicer's filament presets, for naming spools and choosing a profile in the spool setting. Empty when the
    /// slicer is off or unreachable: the sheet then offers the generic setting only, so a failure is not shown.
    private(set) var filaments: [SlicerPreset] = []

    func loadFilaments() async {
        do {
            filaments = try await session.call { try await $0.slicerPresets() }.filaments
        } catch {
            filaments = []
        }
    }

    /// `extruder` is always passed by the caller (derived from the selected spool); the bridge verifies it.
    func load(amsID: Int, slotID: Int, extruder: Int?) async {
        let action = AMSAction.Load(amsID: amsID, slotID: slotID, extruder: extruder)
        await run(success: String(localized: "Loading started.")) { try await $0.send(action) }
    }

    func unload(amsID: Int, extruder: Int?) async {
        let action = AMSAction.Unload(amsID: amsID, extruder: extruder)
        await run(success: String(localized: "Unloading started.")) { try await $0.send(action) }
    }

    func startDrying(amsID: Int, filament: String, tempC: Int, hours: Int) async -> Bool {
        let action = AMSAction.DryStart(amsID: amsID, filament: filament, tempC: tempC, hours: hours)
        return await run(success: String(localized: "Drying started.")) { try await $0.send(action) }
    }

    func setSlot(_ action: AMSAction.SlotSet) async -> Bool {
        await run(success: String(localized: "Spool setting sent.")) { try await $0.send(action) }
    }

    func stopDrying(amsID: Int) async {
        await run(success: String(localized: "Drying stopped.")) { try await $0.send(AMSAction.DryStop(amsID: amsID)) }
    }

    @discardableResult
    private func run(success: String, _ work: (BridgeClient) async throws -> Void) async -> Bool {
        isBusy = true
        outcome = nil
        defer { isBusy = false }
        do {
            try await session.call(work)
            outcome = .sent(success)
            return true
        } catch {
            // A rejected device token opens the login sheet instead of showing a failure.
            if (error as? BridgeError)?.requiresLogin != true { outcome = .failed(RefusalText.text(for: error)) }
            return false
        }
    }
}
