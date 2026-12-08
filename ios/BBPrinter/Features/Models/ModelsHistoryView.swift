import SwiftUI

/// Models opened in the last 7 days, kept on this device. Pushed from the Models side panel and from the Me tab:
/// `ModelsHistoryView(session: session)` is all the Me tab needs.
struct ModelsHistoryView: View {
    let store: ModelsHistoryStore
    let session: BridgeSession
    @State private var files: FilesModel
    @State private var loader: ModelImageLoader?
    @State private var opened: ModelCard?
    @State private var confirmingClear = false
    @Environment(\.modelImageLoader) private var inheritedLoader

    init(store: ModelsHistoryStore = .shared, session: BridgeSession, files: FilesModel? = nil) {
        self.store = store
        self.session = session
        _files = State(initialValue: files ?? FilesModel(gateway: SessionFilesGateway(session: session)))
    }

    private var gateway: SessionModelsGateway { SessionModelsGateway(session: session) }

    var body: some View {
        ScrollView {
            ModelsHistoryContent(entries: store.entries, open: { open($0) })
                .padding(.horizontal, 6)
        }
        .background(Color(.systemGroupedBackground))
        .navigationTitle("Browsing history")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if !store.entries.isEmpty {
                ToolbarItem(placement: .primaryAction) {
                    Button("Clear", role: .destructive) { confirmingClear = true }
                }
            }
        }
        .confirmationDialog("Clear browsing history?", isPresented: $confirmingClear, titleVisibility: .visible) {
            Button("Clear history", role: .destructive) { store.clear() }
        } message: { Text("This only clears the list on this device.") }
        .navigationDestination(item: $opened) { card in
            ModelDetailView(model: ModelDetailModel(id: card.id, gateway: gateway), title: card.title, session: session, files: files)
        }
        .environment(\.modelImageLoader, inheritedLoader ?? loader)
        .onAppear { if inheritedLoader == nil, loader == nil { loader = ModelImageLoader(gateway: gateway) } }
    }

    private func open(_ card: ModelCard) {
        store.record(card)
        opened = card
    }
}

/// The history as plain content, so it can be rendered to an image as well.
struct ModelsHistoryContent: View {
    let entries: [BrowsingEntry]
    let open: (ModelCard) -> Void

    var body: some View {
        if entries.isEmpty {
            ModelsNotice(symbol: "clock.arrow.circlepath", title: String(localized: "Nothing viewed yet"),
                         detail: String(localized: "Models you open stay here for 7 days."))
        } else {
            VStack(alignment: .leading, spacing: Spacing.s) {
                Text("Last 7 days").font(.footnote).foregroundStyle(.secondary).padding(.horizontal, 6)
                ModelGrid(cards: entries.map(\.card), open: open)
            }
        }
    }
}
