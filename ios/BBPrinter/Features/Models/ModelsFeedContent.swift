import SwiftUI

/// One card list (feed tab, search, favourites) as plain content: loading, failure, empty or the masonry grid with
/// infinite scroll. No scroll view, so it can be rendered to an image as well.
struct ModelsFeedContent: View {
    let list: CardList
    let open: (ModelCard) -> Void
    var loadMore: () -> Void = {}
    var retry: () -> Void = {}
    var openAccount: () -> Void = {}
    var emptySymbol = "cube"
    var emptyTitle = String(localized: "No models yet")
    var emptyDetail: String? = String(localized: "Try again later.")

    var body: some View {
        switch list.phase {
        case .idle, .loading where list.isEmpty:
            ModelGridSkeleton()
        case .failed(let message, let needsAccount):
            ModelsNotice(symbol: needsAccount ? "person.crop.circle.badge.exclamationmark" : "wifi.exclamationmark", title: message,
                         actionTitle: needsAccount ? String(localized: "Sign in to MakerWorld") : String(localized: "Try again"),
                         action: needsAccount ? openAccount : retry)
        default:
            if list.isEmpty {
                ModelsNotice(symbol: emptySymbol, title: emptyTitle, detail: emptyDetail)
            } else {
                VStack(spacing: Spacing.m) {
                    if let message = list.inlineError {
                        HStack(spacing: Spacing.s) {
                            Image(systemName: "exclamationmark.triangle").accessibilityHidden(true)
                            Text(verbatim: message).lineLimit(2)
                            Spacer(minLength: Spacing.s)
                            Button("Try again", action: retry)
                        }
                        .font(Typography.meta)
                        .foregroundStyle(.secondary)
                        .padding(.horizontal, Spacing.l)
                        .frame(minHeight: Size.touchTarget)
                    }
                    ModelGrid(cards: list.items, open: open, onReachEnd: loadMore)
                    if list.isLoadingMore { ProgressView().accessibilityLabel("Loading more") }
                }
            }
        }
    }
}
