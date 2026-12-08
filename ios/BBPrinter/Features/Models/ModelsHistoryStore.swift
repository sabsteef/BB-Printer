import Foundation
import Observation

/// One model the user opened, kept on this device only.
nonisolated struct BrowsingEntry: Codable, Equatable, Identifiable, Sendable {
    let card: ModelCard
    let viewedAt: Date
    var id: Int64 { card.id }
}

/// Browsing history of opened models: app-local, newest first, entries older than 7 days drop out.
/// Holds no secrets (only public model facts), so UserDefaults is enough.
@MainActor @Observable
final class ModelsHistoryStore {
    nonisolated static let retention: TimeInterval = 7 * 24 * 3600
    nonisolated static let maxEntries = 200
    static let shared = ModelsHistoryStore()

    private(set) var entries: [BrowsingEntry] = []
    private let defaults: UserDefaults
    private let key: String
    private let now: () -> Date

    init(defaults: UserDefaults = .standard, key: String = "modelsBrowsingHistory", now: @escaping () -> Date = Date.init) {
        self.defaults = defaults
        self.key = key
        self.now = now
        if let data = defaults.data(forKey: key), let saved = try? JSONDecoder().decode([BrowsingEntry].self, from: data) {
            entries = Self.pruned(saved, at: now())
        }
    }

    /// Newest first, nothing older than the retention window, capped.
    nonisolated static func pruned(_ entries: [BrowsingEntry], at date: Date) -> [BrowsingEntry] {
        let cutoff = date.addingTimeInterval(-retention)
        return Array(entries.filter { $0.viewedAt >= cutoff }.sorted { $0.viewedAt > $1.viewedAt }.prefix(maxEntries))
    }

    /// Puts a model at the top; opening it again moves it up instead of adding a duplicate.
    func record(_ card: ModelCard) {
        let rest = entries.filter { $0.id != card.id }
        entries = Self.pruned([BrowsingEntry(card: card, viewedAt: now())] + rest, at: now())
        persist()
    }

    func remove(id: Int64) {
        entries = entries.filter { $0.id != id }
        persist()
    }

    func clear() {
        entries = []
        persist()
    }

    private func persist() {
        if let data = try? JSONEncoder().encode(entries) { defaults.set(data, forKey: key) }
    }
}
