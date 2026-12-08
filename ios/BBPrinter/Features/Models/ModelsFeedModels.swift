import Foundation
import Observation

/// One scrolling list of model cards that loads in pages.
nonisolated struct CardList: Equatable {
    enum Phase: Equatable { case idle, loading, loaded, failed(String, needsAccount: Bool) }

    var items: [ModelCard] = []
    var phase: Phase = .idle
    /// nil: no more pages.
    var nextOffset: Int? = 0
    var isLoadingMore = false
    /// A refresh or extra page failed while items are on screen: they stay, this shows a small notice.
    var inlineError: String?

    var isEmpty: Bool { items.isEmpty }
    var canLoadMore: Bool { nextOffset != nil && !isLoadingMore && phase == .loaded }

    /// Appends without repeating cards the service sent twice.
    mutating func append(_ page: ModelPage) {
        let known = Set(items.map(\.id))
        items += page.items.filter { !known.contains($0.id) }
        nextOffset = page.nextOffset > 0 && !page.items.isEmpty ? page.nextOffset : nil
    }
}

/// Shared loading logic of the feed, search and favourites lists.
@MainActor
protocol CardListLoading: AnyObject {
    var gateway: any ModelsGateway { get }
    var list: CardList { get set }
    func fetch(offset: Int, using api: any MakerWorldBrowseAPI) async throws -> ModelPage
}

extension CardListLoading {
    /// Loads the first page. Items already on screen stay until the new page arrives, and stay when it fails.
    func reload() async {
        let previous = list
        if list.items.isEmpty { list.phase = .loading }
        list.nextOffset = 0
        list.inlineError = nil
        await page(reset: true, previous: previous)
    }

    func loadMore() async {
        guard list.canLoadMore else { return }
        list.isLoadingMore = true
        await page(reset: false, previous: list)
        list.isLoadingMore = false
    }

    private func page(reset: Bool, previous: CardList) async {
        guard let offset = list.nextOffset else { return }
        do {
            let result = try await gateway.call { try await self.fetch(offset: offset, using: $0) }
            if reset { list.items = [] }
            list.append(result)
            list.phase = .loaded
            list.inlineError = nil
        } catch where Self.isCancellation(error) {
            // A cancelled refresh (view left, pull-to-refresh interrupted) is not an error: put things back.
            if reset { list.nextOffset = previous.nextOffset; list.phase = previous.items.isEmpty ? .idle : previous.phase }
        } catch {
            if (error as? BridgeError)?.requiresLogin == true { gateway.requestLogin() }
            let message = ModelsText.message(for: error)
            if reset { list.nextOffset = previous.nextOffset }
            if list.items.isEmpty {
                list.phase = .failed(message, needsAccount: ModelsText.needsAccount(error))
            } else {
                // Transient failure: keep what is shown.
                if list.phase != .loaded { list.phase = .loaded }
                list.inlineError = message
            }
        }
    }

    private static func isCancellation(_ error: any Error) -> Bool {
        error is CancellationError || (error as? URLError)?.code == .cancelled || (error as NSError).code == NSURLErrorCancelled
    }
}

/// The home feed: "For you", "Trending" and the category tabs the bridge lists.
@Observable
final class ModelsHomeModel {
    static let pageSize = 12

    let gateway: any ModelsGateway
    let recommended: FeedList
    let trending: FeedList
    private(set) var categories: [ModelNav] = []
    private(set) var categoryLists: [String: FeedList] = [:]

    init(gateway: any ModelsGateway) {
        self.gateway = gateway
        recommended = FeedList(gateway: gateway, kind: .recommended)
        trending = FeedList(gateway: gateway, kind: .trending)
    }

    func load() async {
        async let a: Void = recommended.reload()
        async let b: Void = trending.reload()
        async let c: Void = loadNavs()
        _ = await (a, b, c)
    }

    /// The category tabs; a failure keeps the tabs from before (or none).
    func loadNavs() async {
        guard let navs = try? await gateway.call({ try await $0.modelNavs() }) else { return }
        let cats = navs.filter(\.isCategory)
        var lists: [String: FeedList] = [:]
        for nav in cats { lists[nav.key] = categoryLists[nav.key] ?? FeedList(gateway: gateway, kind: .nav(nav.key)) }
        categories = cats
        categoryLists = lists
    }

    var needsAccount: Bool {
        [recommended, trending].contains { if case .failed(_, true) = $0.list.phase { true } else { false } }
    }
}

@Observable
final class FeedList: CardListLoading {
    let gateway: any ModelsGateway
    let kind: ModelFeedKind
    var list = CardList()
    /// For you came back as Trending (MakerWorld did not deliver the personal feed, or no MakerWorld account).
    private(set) var servedTrending = false

    init(gateway: any ModelsGateway, kind: ModelFeedKind) {
        self.gateway = gateway
        self.kind = kind
    }

    func fetch(offset: Int, using api: any MakerWorldBrowseAPI) async throws -> ModelPage {
        let page = try await api.modelsFeed(kind: kind, offset: offset, limit: ModelsHomeModel.pageSize)
        if offset == 0 { servedTrending = kind == .recommended && page.source == "Trending" }
        return page
    }
}

/// Search with a debounce: typing restarts the timer, so only a pause sends a request.
@Observable
final class ModelsSearchModel: CardListLoading {
    static let pageSize = 20
    static let maxQueryLength = 80

    let gateway: any ModelsGateway
    var list = CardList()
    var query = "" { didSet { if query != oldValue { schedule() } } }
    var sort: ModelSort = .relevance { didSet { if sort != oldValue { schedule(immediately: true) } } }

    private let debounce: Duration
    private var task: Task<Void, Never>?
    /// What the current results belong to, so a stale answer is dropped.
    private var activeQuery = ""

    init(gateway: any ModelsGateway, debounce: Duration = .milliseconds(400)) {
        self.gateway = gateway
        self.debounce = debounce
    }

    isolated deinit { task?.cancel() }

    var trimmedQuery: String {
        String(query.trimmingCharacters(in: .whitespacesAndNewlines).prefix(Self.maxQueryLength))
    }

    var isSearching: Bool { !trimmedQuery.isEmpty }

    /// Resolves when the search that `query` or `sort` started has finished (tests await this).
    func settle() async { await task?.value }

    private func schedule(immediately: Bool = false) {
        task?.cancel()
        guard isSearching else {
            list = CardList()
            activeQuery = ""
            return
        }
        let wait = immediately ? Duration.zero : debounce
        task = Task { [weak self] in
            try? await Task.sleep(for: wait)
            guard let self, !Task.isCancelled else { return }
            activeQuery = trimmedQuery
            await reload()
        }
    }

    func fetch(offset: Int, using api: any MakerWorldBrowseAPI) async throws -> ModelPage {
        try await api.modelsSearch(query: activeQuery, sort: sort, offset: offset, limit: Self.pageSize)
    }
}

@Observable
final class ModelsFavoritesModel: CardListLoading {
    static let pageSize = 20
    let gateway: any ModelsGateway
    var list = CardList()

    init(gateway: any ModelsGateway) { self.gateway = gateway }

    func fetch(offset: Int, using api: any MakerWorldBrowseAPI) async throws -> ModelPage {
        try await api.modelFavorites(offset: offset, limit: Self.pageSize)
    }
}
