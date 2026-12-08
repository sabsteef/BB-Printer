import SwiftUI

/// "History": finished, failed and stopped jobs recorded by the bridge, as cards with filter chips.
struct HistoryView: View {
    let session: BridgeSession
    @State private var model: HistoryModel
    @State private var result: HistoryEntry.Result?
    @State private var range = HistoryRules.DateRange.all

    init(session: BridgeSession) {
        self.session = session
        _model = State(initialValue: HistoryModel(gateway: SessionExtrasGateway(session: session)))
    }

    private var shown: [HistoryEntry] { HistoryRules.filter(model.entries, result: result, range: range) }

    var body: some View {
        VStack(spacing: 0) {
            filters
            ScrollView {
                LazyVStack(spacing: Spacing.m) { content }.padding(Spacing.l)
            }
            .refreshable { await model.load() }
        }
        .background(SettingsColors.page)
        .navigationTitle("History")
        .navigationBarTitleDisplayMode(.inline)
        .task { await model.load() }
    }

    private var filters: some View {
        HStack(spacing: Spacing.s) {
            Menu {
                Picker("Date filter", selection: $range) { ForEach(HistoryRules.DateRange.allCases) { Text($0.title).tag($0) } }
            } label: { chip(range == .all ? String(localized: "Date filter") : range.title, active: range != .all) }
            Menu {
                Picker("Status", selection: $result) {
                    Text("All statuses").tag(HistoryEntry.Result?.none)
                    ForEach([HistoryEntry.Result.success, .failed, .stopped], id: \.self) { Text(HistoryRules.resultTitle($0)).tag(Optional($0)) }
                }
            } label: { chip(result.map(HistoryRules.resultTitle) ?? String(localized: "Status"), active: result != nil) }
            Spacer(minLength: 0)
        }
        .padding(.horizontal, Spacing.l).padding(.vertical, Spacing.s)
        .background(Color(.systemBackground))
    }

    private func chip(_ title: String, active: Bool) -> some View {
        HStack(spacing: Spacing.xs) {
            Text(title)
            Image(systemName: "arrowtriangle.down.fill").font(.system(size: 8)).accessibilityHidden(true)
        }
        .font(Typography.body)
        .foregroundStyle(active ? Color.accentColor : .primary)
        .padding(.horizontal, Spacing.m).frame(minHeight: 36)
        .background(active ? Color.accentColor.opacity(0.12) : SettingsColors.fill, in: .rect(cornerRadius: Radius.chip))
    }

    @ViewBuilder private var content: some View {
        switch model.phase {
        case .loading:
            ProgressView("Loading history...").frame(maxWidth: .infinity, minHeight: 120)
        case .failed(let text):
            ContentUnavailableView {
                Label("Loading failed", systemImage: "wifi.exclamationmark")
            } description: { Text(text) } actions: {
                Button("Try again") { Task { await model.load() } }
            }
        case .loaded where model.entries.isEmpty:
            ContentUnavailableView("No prints yet", systemImage: "clock.arrow.circlepath",
                                   description: Text("Finished, failed and stopped prints appear here once the bridge has seen them."))
        case .loaded where shown.isEmpty:
            ContentUnavailableView("No results", systemImage: "line.3.horizontal.decrease.circle",
                                   description: Text("No prints for this filter."))
        case .loaded:
            ForEach(shown) { entry in
                NavigationLink { HistoryDetailView(model: model, session: session, entry: entry) } label: { HistoryRow(model: model, entry: entry) }
                    .buttonStyle(.plain)
            }
        }
    }
}

/// Card: thumbnail on the left, status, title, duration and plate line on the right.
struct HistoryRow: View {
    let model: HistoryModel
    let entry: HistoryEntry

    var body: some View {
        HStack(spacing: 0) {
            HistoryThumbnail(model: model, entry: entry)
                .frame(width: 120).frame(maxHeight: .infinity)
                .clipShape(UnevenRoundedRectangle(topLeadingRadius: Radius.chip, bottomLeadingRadius: Radius.chip))
            VStack(alignment: .leading, spacing: Spacing.xs) {
                Text(HistoryRules.resultTitle(entry.result)).font(Typography.cardTitle)
                    .foregroundStyle(HistoryRules.role(entry.result).foreground)
                (entry.file.isEmpty ? Text("Unknown print") : Text(verbatim: entry.file)).font(.body.weight(.semibold)).lineLimit(1)
                Spacer(minLength: Spacing.xs)
                if entry.durationSeconds > 0 {
                    Label(FilesFormat.duration(seconds: entry.durationSeconds), systemImage: "clock")
                        .font(Typography.meta).foregroundStyle(.secondary)
                }
                Text(HistoryRules.plateLine(entry)).font(Typography.meta).foregroundStyle(.secondary)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(Spacing.m)
        }
        .frame(height: 112)
        .background(SettingsColors.card, in: .rect(cornerRadius: Radius.chip))
        .accessibilityElement(children: .combine)
        .accessibilityLabel(HistoryRules.spokenSummary(entry))
    }
}

struct HistoryThumbnail: View {
    let model: HistoryModel
    let entry: HistoryEntry
    @State private var image: UIImage?

    var body: some View {
        Group {
            if let image {
                Image(uiImage: image).resizable().scaledToFit()
            } else {
                Image(systemName: HistoryRules.symbol(entry.result)).font(.title2).foregroundStyle(.secondary)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(SettingsColors.fill)
        .accessibilityHidden(true)
        .task(id: entry.id) {
            if image == nil, let data = await model.thumbnail(for: entry) { image = UIImage(data: data) }
        }
    }
}

struct HistoryDetailView: View {
    let model: HistoryModel
    let session: BridgeSession
    let entry: HistoryEntry
    @State private var files: FilesModel
    @State private var printing: PrinterFile?
    @State private var searched = false

    init(model: HistoryModel, session: BridgeSession, entry: HistoryEntry) {
        self.model = model
        self.session = session
        self.entry = entry
        _files = State(initialValue: FilesModel(gateway: SessionFilesGateway(session: session)))
    }

    private var match: PrinterFile? { HistoryRules.matchingFile(for: entry, in: files.files) }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: Spacing.l) {
                HistoryThumbnail(model: model, entry: entry)
                    .frame(maxWidth: .infinity).frame(height: 200)
                StatusChip(role: HistoryRules.role(entry.result), text: HistoryRules.resultTitle(entry.result))
                Card {
                    VStack(alignment: .leading, spacing: Spacing.m) {
                        line("Plate", "\(entry.plate)")
                        if let start = entry.startedAt { line("Started", start.formatted(.dateTime.day().month(.abbreviated).year().hour().minute())) }
                        if let end = entry.endedAt { line("Finished", end.formatted(.dateTime.day().month(.abbreviated).year().hour().minute())) }
                        line("Duration", FilesFormat.duration(seconds: entry.durationSeconds))
                    }
                }
                if !entry.filaments.isEmpty {
                    Text("Filament").font(Typography.sectionTitle)
                    Card {
                        VStack(alignment: .leading, spacing: Spacing.m) {
                            ForEach(Array(entry.filaments.enumerated()), id: \.offset) { _, filament in
                                HStack(spacing: Spacing.m) {
                                    Circle()
                                        .fill(filament.rgb.map { Color(red: $0.red, green: $0.green, blue: $0.blue) } ?? .clear)
                                        .overlay(Circle().strokeBorder(.secondary.opacity(0.5), lineWidth: 1))
                                        .frame(width: 24, height: 24).accessibilityHidden(true)
                                    Text(filament.type)
                                }
                                .accessibilityElement(children: .combine)
                            }
                        }
                    }
                }
            }
            .padding(Spacing.l)
        }
        .navigationTitle(entry.file.isEmpty ? String(localized: "Print job") : entry.file)
        .navigationBarTitleDisplayMode(.inline)
        .safeAreaInset(edge: .bottom) { reprintBar }
        .task {
            await files.load()
            searched = true
        }
        .sheet(item: $printing) { file in
            NavigationStack { FileDetailView(files: files, file: file) }
        }
    }

    @ViewBuilder private var reprintBar: some View {
        VStack(spacing: Spacing.xs) {
            Button { printing = match } label: {
                Text("Print again").frame(maxWidth: .infinity, minHeight: Size.touchTarget)
            }
            .buttonStyle(.borderedProminent)
            .disabled(match == nil)
            if searched, match == nil {
                Text("The file is no longer on the printer.").font(Typography.meta).foregroundStyle(.secondary)
            }
        }
        .padding(Spacing.l)
        .background(.bar)
    }

    private func line(_ title: LocalizedStringKey, _ value: String) -> some View {
        HStack {
            Text(title).foregroundStyle(.secondary)
            Spacer()
            Text(value)
        }
        .font(Typography.body)
        .accessibilityElement(children: .combine)
    }
}
