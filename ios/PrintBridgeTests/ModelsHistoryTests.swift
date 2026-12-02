import Foundation
import Testing
@testable import PrintBridge

@MainActor @Suite struct ModelsHistoryTests {
    private func store(now: @escaping () -> Date = Date.init) -> (ModelsHistoryStore, UserDefaults) {
        let defaults = UserDefaults(suiteName: "history-\(UUID().uuidString)")!
        return (ModelsHistoryStore(defaults: defaults, key: "k", now: now), defaults)
    }

    @Test func `newest first and reopening moves up without duplicate`() {
        let (store, _) = store()
        store.record(ModelCard(id: 1, title: "a"))
        store.record(ModelCard(id: 2, title: "b"))
        store.record(ModelCard(id: 1, title: "a"))
        #expect(store.entries.map(\.id) == [1, 2])
    }

    @Test func `entries older than seven days drop out`() {
        let base = Date(timeIntervalSince1970: 1_800_000_000)
        let old = BrowsingEntry(card: ModelCard(id: 1, title: "old"), viewedAt: base.addingTimeInterval(-8 * 86_400))
        let fresh = BrowsingEntry(card: ModelCard(id: 2, title: "new"), viewedAt: base.addingTimeInterval(-6 * 86_400))
        #expect(ModelsHistoryStore.pruned([old, fresh], at: base).map(\.id) == [2])
    }

    @Test func `history survives a restart`() {
        let (first, defaults) = store()
        first.record(ModelCard(id: 5, title: "x", author: "Ann", likes: 3, h2dCompatible: true))
        let second = ModelsHistoryStore(defaults: defaults, key: "k")
        #expect(second.entries.first?.card == ModelCard(id: 5, title: "x", author: "Ann", likes: 3, h2dCompatible: true))
    }

    @Test func `clear and remove`() {
        let (store, _) = store()
        store.record(ModelCard(id: 1, title: "a")); store.record(ModelCard(id: 2, title: "b"))
        store.remove(id: 1)
        #expect(store.entries.map(\.id) == [2])
        store.clear()
        #expect(store.entries.isEmpty)
    }
}

@Suite struct ModelsMasonryTests {
    @Test func `columns balance and keep every card once`() {
        let cards = (0..<11).map { ModelCard(id: Int64($0), title: "m\($0)") }
        let split = ModelGrid.columns(cards, width: 180)
        #expect(Set((split.left + split.right).map(\.id)) == Set(cards.map(\.id)))
        #expect(abs(split.left.count - split.right.count) <= 3)
    }

    @Test func `image ratio is stable per id`() {
        #expect(ModelCardView.imageRatio(for: 42) == ModelCardView.imageRatio(for: 42))
    }
}
