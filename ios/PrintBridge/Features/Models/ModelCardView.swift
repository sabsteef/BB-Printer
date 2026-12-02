import SwiftUI

/// Round initial of a name, tinted by the name; stands in for an avatar picture (the feed carries none).
struct AvatarInitial: View {
    let name: String
    var size: CGFloat = 16

    var body: some View {
        let hue = Double(abs(name.unicodeScalars.reduce(7) { ($0 &* 31) &+ Int($1.value) }) % 360) / 360
        Text(name.first.map { String($0).uppercased() } ?? "?")
            .font(.system(size: size * 0.6, weight: .bold))
            .foregroundStyle(.white)
            .frame(width: size, height: size)
            .background(Color(hue: hue, saturation: 0.45, brightness: 0.55), in: .circle)
            .accessibilityHidden(true)
    }
}

/// One model in the masonry grid: picture, 2-line title, author, likes and downloads, optional badge.
struct ModelCardView: View {
    let card: ModelCard

    /// Width/height of the picture. The feed does not send picture sizes, so each model gets a stable ratio
    /// from its id: the grid keeps its shape while pictures load.
    static func imageRatio(for id: Int64) -> CGFloat {
        [1.0, 0.8, 1.25, 0.9, 1.1, 0.75][Int(abs(id) % 6)]
    }

    /// Rough card height for a column width, used to balance the two columns.
    static func estimatedHeight(for card: ModelCard, width: CGFloat) -> CGFloat {
        width / imageRatio(for: card.id) + 78
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Color.clear
                .aspectRatio(Self.imageRatio(for: card.id), contentMode: .fit)
                .overlay { RemoteImage(url: card.coverURL, pointWidth: 190) }
                .overlay(alignment: .topLeading) {
                    if card.h2dCompatible {
                        Label("Fits H2D", systemImage: "checkmark.seal.fill")
                            .font(.caption2.weight(.semibold))
                            .padding(.horizontal, 6).padding(.vertical, 3)
                            .background(.black.opacity(0.6), in: .rect(cornerRadius: 5))
                            .foregroundStyle(.white)
                            .padding(6)
                    }
                }
                .clipped()
            VStack(alignment: .leading, spacing: 6) {
                (card.title.isEmpty ? Text("Model \(card.id)") : Text(verbatim: card.title))
                    .font(.subheadline.weight(.semibold))
                    .foregroundStyle(.primary)
                    .lineLimit(2)
                    .multilineTextAlignment(.leading)
                HStack(spacing: 4) {
                    if let author = card.author, !author.isEmpty {
                        AvatarInitial(name: author)
                        Text(author).lineLimit(1).layoutPriority(-1)
                    }
                    Spacer(minLength: 2)
                    Image(systemName: "hand.thumbsup").imageScale(.small)
                    Text(card.likes.compactCount)
                    Image(systemName: "arrow.down.circle").imageScale(.small).padding(.leading, 4)
                    Text(card.downloads.compactCount)
                }
                .font(.caption)
                .foregroundStyle(.secondary)
            }
            .padding(.horizontal, 8).padding(.vertical, 8)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color(.secondarySystemGroupedBackground), in: .rect(cornerRadius: Radius.chip))
        .clipShape(.rect(cornerRadius: Radius.chip))
        .contentShape(Rectangle())
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Self.spokenLabel(card))
        .accessibilityAddTraits(.isButton)
    }

    static func spokenLabel(_ card: ModelCard) -> String {
        var parts = [card.title.isEmpty ? String(localized: "Model \(card.id)") : card.title]
        if let author = card.author, !author.isEmpty { parts.append(String(localized: "by \(author)")) }
        parts.append(String(localized: "\(card.likes) likes"))
        parts.append(String(localized: "\(card.downloads) downloads"))
        if card.h2dCompatible { parts.append(String(localized: "Fits H2D")) }
        return parts.joined(separator: ", ")
    }
}

/// Two-column masonry: each card goes to the shorter column. Loads more when the last cards scroll into view.
struct ModelGrid: View {
    let cards: [ModelCard]
    let open: (ModelCard) -> Void
    var onReachEnd: (() -> Void)?
    var spacing: CGFloat = 6

    /// Splits cards over two columns by estimated height, keeping order within each column.
    static func columns(_ cards: [ModelCard], width: CGFloat) -> (left: [ModelCard], right: [ModelCard]) {
        var left: [ModelCard] = [], right: [ModelCard] = []
        var lh: CGFloat = 0, rh: CGFloat = 0
        for card in cards {
            let h = ModelCardView.estimatedHeight(for: card, width: width)
            if lh <= rh { left.append(card); lh += h } else { right.append(card); rh += h }
        }
        return (left, right)
    }

    /// How many cards before the end the next page is requested.
    static let prefetch = 4

    var body: some View {
        let split = Self.columns(cards, width: 180)
        HStack(alignment: .top, spacing: spacing) {
            column(split.left)
            column(split.right)
        }
    }

    private func column(_ items: [ModelCard]) -> some View {
        LazyVStack(spacing: spacing) {
            ForEach(items) { card in
                Button { open(card) } label: { ModelCardView(card: card) }
                    .buttonStyle(.plain)
                    .onAppear {
                        if let index = cards.firstIndex(of: card), index >= cards.count - Self.prefetch { onReachEnd?() }
                    }
            }
        }
    }
}

/// Placeholder grid while a list loads.
struct ModelGridSkeleton: View {
    var count = 6

    var body: some View {
        HStack(alignment: .top, spacing: 6) {
            ForEach(0..<2, id: \.self) { col in
                VStack(spacing: 6) {
                    ForEach(0..<(count / 2), id: \.self) { row in
                        VStack(alignment: .leading, spacing: 8) {
                            Rectangle().fill(Palette.cardSurface.color)
                                .aspectRatio([1.0, 0.8, 1.25][(row + col) % 3], contentMode: .fit)
                            RoundedRectangle(cornerRadius: 4).fill(Palette.cardSurface.color).frame(height: 14).padding(.horizontal, 8)
                            RoundedRectangle(cornerRadius: 4).fill(Palette.cardSurface.color).frame(width: 80, height: 12).padding(.horizontal, 8).padding(.bottom, 8)
                        }
                        .background(Color(.secondarySystemGroupedBackground), in: .rect(cornerRadius: Radius.chip))
                    }
                }
            }
        }
        .redacted(reason: .placeholder)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Loading model")
    }
}

/// Message with an optional action, for empty and failed lists.
struct ModelsNotice: View {
    let symbol: String
    let title: String
    var detail: String?
    var actionTitle: String?
    var action: (() -> Void)?

    var body: some View {
        VStack(spacing: Spacing.m) {
            Image(systemName: symbol).font(.largeTitle).foregroundStyle(.secondary).accessibilityHidden(true)
            Text(title).font(Typography.sectionTitle).multilineTextAlignment(.center)
            if let detail {
                Text(detail).font(Typography.body).foregroundStyle(.secondary).multilineTextAlignment(.center)
            }
            if let actionTitle, let action {
                Button(actionTitle, action: action).buttonStyle(.borderedProminent)
            }
        }
        .frame(maxWidth: .infinity)
        .padding(Spacing.xl)
        .accessibilityElement(children: .contain)
    }
}
