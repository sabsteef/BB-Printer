import Foundation
import Observation

@Observable
final class ModelDetailModel {
    enum Phase: Equatable { case loading, loaded(ModelDetail), failed(String, needsAccount: Bool) }

    let id: Int64
    let gateway: any ModelsGateway
    private(set) var phase: Phase = .loading
    var selectedInstance: Int64?
    private(set) var favoriteError: String?
    private(set) var isTogglingFavorite = false

    init(id: Int64, gateway: any ModelsGateway) {
        self.id = id
        self.gateway = gateway
    }

    var detail: ModelDetail? { if case .loaded(let d) = phase { d } else { nil } }

    var selectedProfile: ModelProfile? {
        detail?.profiles.first { $0.instanceID == selectedInstance }
    }

    func load() async {
        phase = .loading
        do {
            let detail = try await gateway.call { try await $0.modelDetail(id: self.id) }
            selectedInstance = Self.preferredProfile(in: detail)?.instanceID
            phase = .loaded(detail)
        } catch is CancellationError {
            return
        } catch {
            if (error as? BridgeError)?.requiresLogin == true { gateway.requestLogin() }
            phase = .failed(ModelsText.message(for: error), needsAccount: ModelsText.needsAccount(error))
        }
    }

    /// The first profile the printer can print now, otherwise the first one.
    static func preferredProfile(in detail: ModelDetail) -> ModelProfile? {
        detail.profiles.first { $0.status == .ready } ?? detail.profiles.first
    }

    /// With the NAS slicer on, every profile goes through "Slice and print" and no blocker text shows.
    static func usesSlicer(slicerOn: Bool) -> Bool { slicerOn }

    /// Why "Print" is off for a profile, or nil when it can go.
    static func printBlocker(_ profile: ModelProfile) -> String? {
        switch profile.status {
        // MakerWorld serves project files without G-code, so even an H2D profile
        // with the right nozzle cannot be printed until the NAS slicer exists.
        case .ready: String(localized: "MakerWorld downloads come without G-code, so every model has to be sliced first. Turn on the NAS slicer on the bridge to slice and print.")
        case .nozzleMismatch:
            String(localized: "This profile is for a different nozzle (\(profile.nozzleDiameter.formatted(.number.precision(.fractionLength(0...2))))) than the one on the H2D now.")
        case .resliceNeeded:
            String(localized: "This profile was sliced for another printer. Re-slice it for the H2D in Bambu Studio first.")
        case .otherPrinter:
            if let sliced = ModelProfileRow.slicedFor(profile) {
                String(localized: "This profile was sliced for \(sliced), not for the H2D.")
            } else {
                String(localized: "This profile is not made for the H2D.")
            }
        }
    }

    func toggleFavorite() async {
        guard case .loaded(var current) = phase, !isTogglingFavorite else { return }
        guard gateway.canControl else {
            gateway.requestLogin()
            return
        }
        let target = !current.favorited
        isTogglingFavorite = true
        favoriteError = nil
        defer { isTogglingFavorite = false }
        // Optimistic: show the new state at once, put it back when the bridge refuses.
        let previous = current
        current.favorited = target
        phase = .loaded(current)
        do {
            try await gateway.call { try await $0.setModelFavorite(id: self.id, on: target) }
        } catch {
            phase = .loaded(previous)
            if (error as? BridgeError)?.requiresLogin == true { gateway.requestLogin() }
            favoriteError = ModelsText.needsAccount(error) ? String(localized: "Sign in to MakerWorld to save favorites.") : ModelsText.message(for: error)
        }
    }
}
