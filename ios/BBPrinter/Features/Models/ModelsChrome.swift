import SwiftUI

/// The tabs under the search pill: For you, Trending, the categories from the bridge, Favorites.
enum ModelsTab: Hashable, Identifiable {
    case forYou, trending, category(ModelNav), favorites

    var id: String {
        switch self {
        case .forYou: "forYou"
        case .trending: "trending"
        case .category(let nav): nav.key
        case .favorites: "favorites"
        }
    }

    var title: String {
        switch self {
        case .forYou: String(localized: "For You")
        case .trending: String(localized: "Trending models")
        case .category(let nav): nav.name
        case .favorites: String(localized: "Favorites")
        }
    }

    static func all(categories: [ModelNav]) -> [ModelsTab] { [.forYou, .trending] + categories.map(ModelsTab.category) + [.favorites] }
}

/// Top row: menu button, search pill. (The bell of the original app has no counterpart here yet.)
struct ModelsTopBar: View {
    @Binding var query: String
    let openMenu: () -> Void
    @FocusState private var focused: Bool

    var body: some View {
        HStack(spacing: Spacing.m) {
            Button(action: openMenu) {
                Image(systemName: "line.3.horizontal").font(.title3).frame(width: Size.touchTarget, height: Size.touchTarget)
            }
            .foregroundStyle(.primary)
            .accessibilityLabel("Menu")
            HStack(spacing: Spacing.s) {
                Image(systemName: "magnifyingglass").foregroundStyle(.secondary).accessibilityHidden(true)
                TextField("Search MakerWorld", text: $query)
                    .focused($focused)
                    .submitLabel(.search)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                if !query.isEmpty {
                    Button { query = "" } label: { Image(systemName: "xmark.circle.fill").foregroundStyle(.secondary) }
                        .accessibilityLabel("Clear search")
                }
            }
            .padding(.horizontal, Spacing.m)
            .frame(height: 36)
            .background(Color(.tertiarySystemFill), in: .capsule)
        }
        .padding(.leading, Spacing.xs)
        .padding(.trailing, Spacing.l)
    }
}

/// Scrollable tab strip: active tab in the accent colour with a 2 pt underline.
struct ModelsTabStrip: View {
    @Binding var selection: ModelsTab
    var categories: [ModelNav] = []

    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        ScrollViewReader { proxy in
            ScrollView(.horizontal, showsIndicators: false) {
                strip
            }
            // A swipe between pages changes the selection; keep the active tab in view.
            .onChange(of: selection) { _, tab in
                withAnimation(reduceMotion ? nil : .snappy) { proxy.scrollTo(tab.id, anchor: .center) }
            }
        }
    }

    private var strip: some View {
        HStack(spacing: Spacing.xl) {
            ForEach(ModelsTab.all(categories: categories)) { tab in
                Button { withAnimation(reduceMotion ? nil : .snappy) { selection = tab } } label: {
                    VStack(spacing: 5) {
                        Text(tab.title)
                            .font(.subheadline.weight(selection == tab ? .semibold : .regular))
                            .foregroundStyle(selection == tab ? Color.accentColor : .primary)
                        Capsule().fill(selection == tab ? Color.accentColor : .clear).frame(width: 20, height: 2)
                    }
                    .frame(minHeight: 36)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(selection == tab ? [.isButton, .isSelected] : .isButton)
                .id(tab.id)
            }
        }
        .padding(.horizontal, Spacing.l)
    }
}

/// Side panel that slides in from the left: Browsegeschiedenis, Collecties and the MakerWorld account.
struct ModelsSidePanel: View {
    let openHistory: () -> Void
    let openCollections: () -> Void
    let openAccount: () -> Void
    let close: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: Spacing.l) {
            HStack {
                Text("MakerWorld").font(.title3.bold())
                Spacer()
                Button(action: close) { Image(systemName: "xmark").frame(width: Size.touchTarget, height: Size.touchTarget) }
                    .foregroundStyle(.secondary)
                    .accessibilityLabel("Close menu")
            }
            VStack(spacing: 0) {
                row("clock.arrow.circlepath", "Browsing history", openHistory)
                Divider().padding(.leading, 52)
                row("bookmark", "Collections", openCollections)
            }
            .background(Color(.secondarySystemGroupedBackground), in: .rect(cornerRadius: Radius.tile))
            VStack(spacing: 0) {
                row("person.crop.circle", "MakerWorld account", openAccount)
            }
            .background(Color(.secondarySystemGroupedBackground), in: .rect(cornerRadius: Radius.tile))
            Spacer()
        }
        .padding(.horizontal, Spacing.l)
        .padding(.top, Spacing.s)
        .frame(width: 300)
        .frame(maxHeight: .infinity)
        .background(Color(.systemGroupedBackground))
    }

    private func row(_ symbol: String, _ title: LocalizedStringKey, _ action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack(spacing: Spacing.m) {
                Image(systemName: symbol).frame(width: 24).foregroundStyle(.primary)
                Text(title).font(.subheadline)
                Spacer()
                Image(systemName: "chevron.right").font(.caption).foregroundStyle(.tertiary)
            }
            .padding(.horizontal, Spacing.l)
            .frame(minHeight: 52)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
    }
}
