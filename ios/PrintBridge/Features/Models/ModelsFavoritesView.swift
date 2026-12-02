import SwiftUI

/// The models liked on the MakerWorld account ("Collecties" in the side panel).
struct ModelsFavoritesView: View {
    @State var model: ModelsFavoritesModel
    let session: BridgeSession
    let files: FilesModel
    @State private var opened: ModelCard?
    @State private var presentingAccount = false

    var body: some View {
        ScrollView {
            ModelsFeedContent(list: model.list, open: open, loadMore: { Task { await model.loadMore() } },
                              retry: { Task { await model.reload() } }, openAccount: { presentingAccount = true },
                              emptySymbol: "heart", emptyTitle: String(localized: "No favorites yet"),
                              emptyDetail: String(localized: "Tap the heart on a model to save it here."))
                .padding(.horizontal, 6)
        }
        .background(Color(.systemGroupedBackground))
        .navigationTitle("Favorites")
        .navigationBarTitleDisplayMode(.inline)
        .navigationDestination(item: $opened) { card in
            ModelDetailView(model: ModelDetailModel(id: card.id, gateway: model.gateway), title: card.title, session: session, files: files)
        }
        .sheet(isPresented: $presentingAccount) {
            ModelsAccountSheet(model: ModelsAccountModel(gateway: model.gateway)) { Task { await model.reload() } }
        }
        .task { if model.list.phase == .idle { await model.reload() } }
        .refreshable { await model.reload() }
    }

    private func open(_ card: ModelCard) {
        ModelsHistoryStore.shared.record(card)
        opened = card
    }
}
