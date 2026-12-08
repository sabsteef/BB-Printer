import SwiftUI

/// The Models tab: browse and search MakerWorld, open a model, print one of its profiles.
struct ModelsRootView: View {
    let session: BridgeSession
    @State private var home: ModelsHomeModel
    @State private var search: ModelsSearchModel
    @State private var favorites: ModelsFavoritesModel
    @State private var loader: ModelImageLoader
    @State private var files: FilesModel
    @State private var tab: ModelsTab = .forYou
    @State private var presentingAccount = false
    @State private var showingPanel = false
    @State private var showingHistory = false
    @State private var showingCollections = false
    @State private var opened: ModelCard?
    private let history = ModelsHistoryStore.shared

    init(session: BridgeSession) {
        self.session = session
        let gateway = SessionModelsGateway(session: session)
        _home = State(initialValue: ModelsHomeModel(gateway: gateway))
        _search = State(initialValue: ModelsSearchModel(gateway: gateway))
        _favorites = State(initialValue: ModelsFavoritesModel(gateway: gateway))
        _loader = State(initialValue: ModelImageLoader(gateway: gateway))
        _files = State(initialValue: FilesModel(gateway: SessionFilesGateway(session: session)))
    }

    private var gateway: SessionModelsGateway { SessionModelsGateway(session: session) }

    var body: some View {
        ZStack(alignment: .leading) {
            VStack(spacing: 0) {
                ModelsTopBar(query: $search.query) { withAnimation(.snappy) { showingPanel = true } }
                if search.isSearching {
                    sortRow
                    feed { searchContent }
                } else {
                    ModelsTabStrip(selection: $tab, categories: home.categories)
                    // One page per tab: swiping left or right moves to the next or previous category.
                    TabView(selection: $tab) {
                        ForEach(ModelsTab.all(categories: home.categories)) { page in
                            feed { content(for: page) }.tag(page)
                        }
                    }
                    .tabViewStyle(.page(indexDisplayMode: .never))
                }
            }
            .background(Color(.systemGroupedBackground))
            .allowsHitTesting(!showingPanel)
            if showingPanel { panel }
        }
        .toolbar(.hidden, for: .navigationBar)
        .navigationDestination(item: $opened) { card in
            ModelDetailView(model: ModelDetailModel(id: card.id, gateway: gateway), title: card.title, session: session, files: files)
                .environment(\.modelImageLoader, loader)
        }
        .navigationDestination(isPresented: $showingHistory) {
            ModelsHistoryView(store: history, session: session, files: files).environment(\.modelImageLoader, loader)
        }
        .navigationDestination(isPresented: $showingCollections) {
            ModelsFavoritesView(model: ModelsFavoritesModel(gateway: gateway), session: session, files: files)
                .environment(\.modelImageLoader, loader)
        }
        .sheet(isPresented: $presentingAccount) {
            ModelsAccountSheet(model: ModelsAccountModel(gateway: gateway)) { Task { await home.load() } }
        }
        .environment(\.modelImageLoader, loader)
        .task { if home.recommended.list.phase == .idle { await home.load() } }
        .task(id: tab) {
            switch tab {
            case .favorites: if favorites.list.phase == .idle { await favorites.reload() }
            case .category(let nav): if let feed = home.categoryLists[nav.key], feed.list.phase == .idle { await feed.reload() }
            default: break
            }
        }
        .task(id: home.categories) {
            // The category list can arrive after a category tab was picked.
            if case .category(let nav) = tab, let feed = home.categoryLists[nav.key], feed.list.phase == .idle { await feed.reload() }
        }
    }

    private func open(_ card: ModelCard) {
        history.record(card)
        opened = card
    }

    private func reload() async {
        if search.isSearching { await search.reload() } else if tab == .favorites { await favorites.reload() } else {
            switch tab {
            case .category(let nav): await home.categoryLists[nav.key]?.reload()
            case .forYou, .trending: await home.load()
            case .favorites: break
            }
        }
    }

    private func feed(@ViewBuilder _ content: () -> some View) -> some View {
        ScrollView {
            content().padding(.horizontal, 6).padding(.bottom, Spacing.l)
        }
        .scrollDismissesKeyboard(.interactively)
        .refreshable { await reload() }
    }

    private var searchContent: some View {
        ModelsFeedContent(list: search.list, open: open, loadMore: { Task { await search.loadMore() } },
                          retry: { Task { await search.reload() } }, openAccount: { presentingAccount = true },
                          emptySymbol: "magnifyingglass", emptyTitle: String(localized: "No models found"), emptyDetail: String(localized: "Try a different search term."))
    }

    @ViewBuilder private func content(for tab: ModelsTab) -> some View {
        switch tab {
        case .forYou:
            VStack(spacing: Spacing.s) {
                if home.recommended.servedTrending {
                    StatusBanner(role: .info, message: String(localized: "MakerWorld has no personal recommendations for you right now, so this shows Trending."))
                        .padding(.top, Spacing.s)
                }
                ModelsFeedContent(list: home.recommended.list, open: open, loadMore: { Task { await home.recommended.loadMore() } },
                                  retry: { Task { await home.load() } }, openAccount: { presentingAccount = true })
            }
        case .trending:
            ModelsFeedContent(list: home.trending.list, open: open, loadMore: { Task { await home.trending.loadMore() } },
                              retry: { Task { await home.load() } }, openAccount: { presentingAccount = true })
        case .category(let nav):
            if let feed = home.categoryLists[nav.key] {
                ModelsFeedContent(list: feed.list, open: open, loadMore: { Task { await feed.loadMore() } },
                                  retry: { Task { await feed.reload() } }, openAccount: { presentingAccount = true })
            }
        case .favorites:
            ModelsFeedContent(list: favorites.list, open: open, loadMore: { Task { await favorites.loadMore() } },
                              retry: { Task { await favorites.reload() } }, openAccount: { presentingAccount = true },
                              emptySymbol: "heart", emptyTitle: String(localized: "No favorites yet"),
                              emptyDetail: String(localized: "Tap the heart on a model to save it here."))
        }
    }

    private var sortRow: some View {
        HStack {
            Text("Search results").font(.subheadline.weight(.semibold))
            Spacer()
            Menu {
                Picker("Sort by", selection: $search.sort) {
                    ForEach(ModelSort.allCases) { Text($0.title).tag($0) }
                }
            } label: { Label("Sort", systemImage: "arrow.up.arrow.down").font(.subheadline) }
        }
        .padding(.horizontal, Spacing.l)
        .frame(minHeight: 36)
    }

    private var panel: some View {
        ZStack(alignment: .leading) {
            Color.black.opacity(0.35).ignoresSafeArea()
                .onTapGesture { withAnimation(.snappy) { showingPanel = false } }
                .accessibilityHidden(true)
            ModelsSidePanel(
                openHistory: { showingPanel = false; showingHistory = true },
                openCollections: { showingPanel = false; showingCollections = true },
                openAccount: { showingPanel = false; presentingAccount = true },
                close: { withAnimation(.snappy) { showingPanel = false } })
                .transition(.move(edge: .leading))
        }
        .transition(.opacity)
    }
}
