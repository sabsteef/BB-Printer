import SwiftUI

/// The model page as plain content (no scroll view), so it can be rendered to an image as well.
struct ModelDetailContent: View {
    let detail: ModelDetail
    let selectedInstance: Int64?
    let onSelect: (Int64) -> Void
    /// ImageRenderer cannot draw a paging TabView; renders show the first picture only.
    var staticImages = false

    var body: some View {
        VStack(alignment: .leading, spacing: Spacing.l) {
            ModelImageCarousel(images: detail.images, title: detail.title, isStatic: staticImages)
            VStack(alignment: .leading, spacing: Spacing.l) {
                Text(detail.title).font(.title3.bold()).accessibilityAddTraits(.isHeader)
                authorRow
                stats
                if !detail.description.isEmpty {
                    Text(detail.description)
                        .font(Typography.body)
                        .lineLimit(12)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                profiles
            }
            .padding(.horizontal, Spacing.l)
        }
    }

    private var authorRow: some View {
        HStack(spacing: Spacing.s) {
            if let avatar = detail.author.avatarURL {
                RemoteImage(url: avatar, pointWidth: 28).frame(width: 28, height: 28).clipShape(.circle)
            } else {
                AvatarInitial(name: detail.author.name, size: 28)
            }
            (detail.author.name.isEmpty ? Text("Unknown creator") : Text(verbatim: detail.author.name)).font(Typography.body.weight(.medium))
            Spacer()
        }
        .accessibilityElement(children: .combine)
    }

    private var stats: some View {
        HStack(spacing: 0) {
            stat("hand.thumbsup", detail.likes, "Likes")
            Divider().frame(height: 28)
            stat("arrow.down.circle", detail.downloads, "Downloads")
            Divider().frame(height: 28)
            stat("printer", detail.prints, "Printed")
        }
        .padding(.vertical, Spacing.m)
        .background(Color(.secondarySystemGroupedBackground), in: .rect(cornerRadius: Radius.tile))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(detail.likes) likes, \(detail.downloads) downloads, printed \(detail.prints) times")
    }

    private func stat(_ symbol: String, _ value: Int, _ label: LocalizedStringKey) -> some View {
        VStack(spacing: 2) {
            Label(value.compactCount, systemImage: symbol).font(.headline)
            Text(label).font(.caption).foregroundStyle(.secondary)
        }
        .frame(maxWidth: .infinity)
    }

    private var profiles: some View {
        VStack(alignment: .leading, spacing: Spacing.m) {
            Text("Profiles").font(Typography.sectionTitle).accessibilityAddTraits(.isHeader)
            if detail.profiles.isEmpty {
                ModelsNotice(symbol: "square.stack.3d.up.slash", title: String(localized: "No profiles"), detail: String(localized: "This model has no printable profiles."))
            } else {
                ForEach(detail.profiles) { profile in
                    ModelProfileRow(profile: profile, isSelected: profile.instanceID == selectedInstance) { onSelect(profile.instanceID) }
                }
            }
        }
    }
}

/// Image pager with a position label.
struct ModelImageCarousel: View {
    let images: [URL]
    let title: String
    var isStatic = false
    @State private var page = 0

    var body: some View {
        Group {
            if images.count > 1 && !isStatic {
                TabView(selection: $page) {
                    ForEach(Array(images.enumerated()), id: \.offset) { index, url in
                        RemoteImage(url: url, pointWidth: 400).tag(index)
                    }
                }
                .tabViewStyle(.page(indexDisplayMode: .never))
            } else {
                RemoteImage(url: images.first, pointWidth: 400)
            }
        }
        .aspectRatio(4.0 / 3.0, contentMode: .fit)
        .overlay(alignment: .bottomTrailing) {
            if images.count > 1 {
                Text(verbatim: "\(page + 1)/\(images.count)")
                    .font(.caption.weight(.semibold).monospacedDigit())
                    .foregroundStyle(.white)
                    .padding(.horizontal, 10).padding(.vertical, 4)
                    .background(.black.opacity(0.55), in: .capsule)
                    .padding(Spacing.m)
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(images.count > 1 ? Text("Image \(page + 1) of \(images.count): \(title)") : Text("Image of \(title)"))
        .accessibilityAdjustableAction { direction in
            switch direction {
            case .increment: page = min(page + 1, images.count - 1)
            case .decrement: page = max(page - 1, 0)
            @unknown default: break
            }
        }
    }
}

struct ModelProfileRow: View {
    let profile: ModelProfile
    let isSelected: Bool
    let onTap: () -> Void

    var body: some View {
        Button(action: onTap) {
            VStack(alignment: .leading, spacing: Spacing.s) {
                HStack(alignment: .firstTextBaseline) {
                    (profile.title.isEmpty ? Text("Profile \(profile.profileID)") : Text(verbatim: profile.title))
                        .font(Typography.cardTitle)
                        .foregroundStyle(.primary)
                        .multilineTextAlignment(.leading)
                    Spacer(minLength: Spacing.s)
                    Self.badge(profile)
                    if isSelected { Image(systemName: "checkmark.circle.fill").foregroundStyle(.tint).accessibilityHidden(true) }
                }
                Text(Self.facts(profile)).font(Typography.meta).foregroundStyle(.secondary).multilineTextAlignment(.leading)
                if !profile.filaments.isEmpty {
                    HStack(spacing: Spacing.s) {
                        ForEach(Array(profile.filaments.enumerated()), id: \.offset) { _, f in
                            HStack(spacing: Spacing.xs) {
                                Circle().fill(Self.color(f.color)).frame(width: 12, height: 12)
                                    .overlay(Circle().strokeBorder(.secondary.opacity(0.5), lineWidth: 0.5))
                                Text(Self.filamentText(f)).font(Typography.meta)
                            }
                        }
                    }
                    .foregroundStyle(.secondary)
                }
            }
            .padding(Spacing.m)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Color(.secondarySystemGroupedBackground), in: .rect(cornerRadius: Radius.tile))
            .overlay { if isSelected { RoundedRectangle(cornerRadius: Radius.tile).strokeBorder(Color.accentColor, lineWidth: 2) } }
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text(verbatim: "\(profile.title). \(Self.badgeText(profile)). \(Self.facts(profile))"))
        .accessibilityAddTraits(isSelected ? [.isButton, .isSelected] : .isButton)
    }

    /// "A1 · 0.4" style text for what the profile was sliced for; nil when unknown.
    static func slicedFor(_ p: ModelProfile) -> String? {
        guard let name = p.printerName, !name.isEmpty else { return nil }
        guard p.nozzleDiameter > 0 else { return name }
        return "\(name) · \(p.nozzleDiameter.formatted(.number.precision(.fractionLength(0...2))))"
    }

    static func badgeText(_ p: ModelProfile) -> String {
        let nozzle = p.nozzleDiameter.formatted(.number.precision(.fractionLength(0...2)))
        switch p.status {
        case .ready: return String(localized: "Fits H2D")
        case .nozzleMismatch: return String(localized: "H2D, other nozzle (\(nozzle))")
        case .resliceNeeded: return String(localized: "Re-slice needed")
        case .otherPrinter:
            guard let name = p.printerName, !name.isEmpty else { return String(localized: "Not for H2D") }
            return String(localized: "For \(name)")
        }
    }

    @ViewBuilder static func badge(_ p: ModelProfile) -> some View {
        switch p.status {
        case .ready: StatusChip(role: .success, text: badgeText(p))
        case .nozzleMismatch, .resliceNeeded: StatusChip(role: .warning, text: badgeText(p))
        case .otherPrinter: StatusChip(role: .neutral, text: badgeText(p), symbol: "nosign")
        }
    }

    static func facts(_ p: ModelProfile) -> String {
        var parts = [String(localized: "\(p.plates) plates"), p.printSeconds.printDurationText]
        if p.weightGrams > 0 { parts.append(Measurement(value: p.weightGrams, unit: UnitMass.grams).formatted(.measurement(width: .abbreviated, usage: .asProvided, numberFormatStyle: .number.precision(.fractionLength(0...1))))) }
        if p.needsAMS { parts.append(String(localized: "Needs AMS")) }
        if let sliced = slicedFor(p) { parts.append(String(localized: "Sliced for \(sliced)")) }
        return parts.joined(separator: " · ")
    }

    static func filamentText(_ f: ModelFilament) -> String {
        guard f.grams > 0 else { return f.type }
        return "\(f.type) \(Int(f.grams.rounded())) g"
    }

    /// RRGGBB or RRGGBBAA; anything else shows as grey.
    static func color(_ hex: String?) -> Color {
        guard let hex, hex.count >= 6, let value = UInt32(hex.prefix(6), radix: 16) else { return .gray }
        return Color(red: Double((value >> 16) & 0xFF) / 255, green: Double((value >> 8) & 0xFF) / 255, blue: Double(value & 0xFF) / 255)
    }
}
