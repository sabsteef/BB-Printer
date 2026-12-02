import Foundation
import Observation

/// "Skip objects" sheet: lists the objects of the running job and skips the ticked ones.
@Observable
final class SkipObjectsModel {
    enum Phase: Equatable { case loading, loaded, failed(String), done }

    private(set) var phase: Phase = .loading
    private(set) var objects: [JobObject] = []
    private(set) var selected: Set<Int> = []
    private(set) var isSending = false
    var message: String?
    let gateway: any ExtrasGateway

    init(gateway: any ExtrasGateway) { self.gateway = gateway }

    private var skippable: [JobObject] { objects.filter { !$0.skipped } }

    /// Skipping every remaining object would be a stop; the printer is not asked for that here.
    var canConfirm: Bool { !selected.isEmpty && selected.count < skippable.count && !isSending }
    var wouldSkipAll: Bool { !selected.isEmpty && selected.count == skippable.count }

    func load() async {
        phase = .loading
        do {
            objects = try await gateway.call { try await $0.jobObjects() }.objects
            selected = []
            phase = .loaded
        } catch {
            phase = .failed(ExtrasText.message(for: error) ?? String(localized: "The objects could not be loaded."))
        }
    }

    func toggle(_ id: Int) {
        guard objects.contains(where: { $0.id == id && !$0.skipped }) else { return }
        if selected.contains(id) { selected.remove(id) } else { selected.insert(id) }
    }

    /// Call after the user confirmed the dialog. Returns true when the printer accepted the command.
    @discardableResult
    func skip() async -> Bool {
        guard gateway.canControl else { gateway.requestLogin(); return false }
        guard canConfirm else { return false }
        isSending = true
        defer { isSending = false }
        let ids = objects.map(\.id).filter(selected.contains)
        do {
            try await gateway.call { try await $0.skipObjects(ids: ids) }
            phase = .done
            return true
        } catch {
            message = ExtrasText.message(for: error)
            return false
        }
    }
}
