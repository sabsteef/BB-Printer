import Foundation
import Observation

@Observable
final class HistoryModel {
    enum Phase: Equatable {
        case loading
        case loaded
        case failed(String)
    }

    private(set) var phase: Phase = .loading
    private(set) var entries: [HistoryEntry] = []
    let gateway: any ExtrasGateway

    init(gateway: any ExtrasGateway) { self.gateway = gateway }

    func load() async {
        do {
            entries = try await gateway.call { try await $0.history() }.entries
            phase = .loaded
        } catch {
            if let text = ExtrasText.message(for: error) { phase = .failed(text) }
        }
    }

    /// nil when the bridge has no picture (not cached, or a print is running).
    func thumbnail(for entry: HistoryEntry) async -> Data? {
        let id = entry.id
        return try? await gateway.call { try await $0.historyThumbnail(id: id) }
    }
}
