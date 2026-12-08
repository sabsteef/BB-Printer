import SwiftUI

struct FileDetailView: View {
    let files: FilesModel
    /// Opens the print flow; by default the print sheet. The button only shows when the gateway can print.
    var onPrint: (() -> Void)?
    @State private var printModel: PrintSheetModel?
    @State private var printNeedsLogin = false
    @State private var model: FileDetailModel
    @State private var confirmingDelete = false
    @State private var deleteError: String?
    @Environment(\.dismiss) private var dismiss
    @ScaledMetric private var thumbSize: CGFloat = 112

    init(files: FilesModel, file: PrinterFile, onPrint: (() -> Void)? = nil) {
        self.files = files
        self.onPrint = onPrint
        _model = State(initialValue: FileDetailModel(file: file, directory: files.folder.directory, gateway: files.gateway))
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: Spacing.xl) {
                switch model.state {
                case .loading:
                    ProgressView("Loading details...").frame(maxWidth: .infinity, minHeight: 160)
                case .fetching:
                    VStack(spacing: Spacing.s) {
                        ProgressView()
                        Text("The file is being fetched from the printer...").font(Typography.body).foregroundStyle(.secondary)
                    }
                    .frame(maxWidth: .infinity, minHeight: 160)
                    .accessibilityElement(children: .combine)
                case .failed(let message):
                    ContentUnavailableView {
                        Label("Loading details failed", systemImage: "exclamationmark.triangle")
                    } description: { Text(message) } actions: {
                        Button("Try again") { Task { await model.load() } }
                    }
                case .ready(let meta):
                    ready(meta)
                }
            }
            .padding(Spacing.l)
        }
        .navigationTitle(model.file.name)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            // The printer offers no delete for its internal storage in LAN mode (fun2 bit 17 off).
            if model.file.storage.canDelete {
                ToolbarItem(placement: .primaryAction) {
                    Button("Delete", systemImage: "trash", role: .destructive) {
                        if files.canControl { confirmingDelete = true } else { files.gateway.requestLogin() }
                    }
                }
            }
        }
        .confirmationDialog("Delete \(model.file.name)?", isPresented: $confirmingDelete, titleVisibility: .visible) {
            Button("Delete", role: .destructive) {
                Task {
                    files.requestDelete(model.file)
                    deleteError = await files.confirmDelete(reportInAlert: false)
                    if !files.files.contains(where: { $0.name == model.file.name }) { dismiss() }
                }
            }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("This cannot be undone.")
        }
        .alert("Deleting failed", isPresented: Binding(get: { deleteError != nil }, set: { if !$0 { deleteError = nil } })) {
            Button("OK", role: .cancel) {}
        } message: {
            Text(deleteError ?? "")
        }
        .safeAreaInset(edge: .bottom) { printBar }
        .sheet(item: $printModel, onDismiss: {
            if printNeedsLogin {
                printNeedsLogin = false
                files.gateway.requestLogin()
            }
        }) { model in
            PrintSheet(model: model, onNeedsLogin: { printNeedsLogin = true })
        }
        .task { await model.load() }
    }

    @ViewBuilder private var printBar: some View {
        if onPrint != nil || files.gateway.printGateway != nil {
            Button(action: { if let onPrint { onPrint() } else { openPrint() } }) {
                Text("Start print").frame(maxWidth: .infinity, minHeight: Size.touchTarget)
            }
            .buttonStyle(.borderedProminent)
            .disabled(model.meta?.isPrintable != true)
            .padding(Spacing.l)
            .background(.bar)
        }
    }

    private func openPrint() {
        guard let gateway = files.gateway.printGateway, let meta = model.meta, let plate = model.selected else { return }
        guard files.canControl else { return files.gateway.requestLogin() }
        printModel = PrintSheetModel(file: model.file, directory: model.directory, meta: meta, initialPlate: plate.index,
                                     thumbnails: model.thumbnails, gateway: gateway)
    }

    @ViewBuilder private func ready(_ meta: FileMeta) -> some View {
        if !meta.isPrintable {
            StatusBanner(role: .warning, message: String(localized: "This file is not sliced and cannot be printed."))
        }
        VStack(alignment: .leading, spacing: Spacing.s) {
            Text(meta.plates.count > 1 ? LocalizedStringKey("Plate to print") : LocalizedStringKey("Plate")).font(Typography.sectionTitle)
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: Spacing.m) {
                    ForEach(meta.plates) { plate in plateCard(plate) }
                }
            }
        }
        if let plate = model.selected, !plate.filaments.isEmpty {
            VStack(alignment: .leading, spacing: Spacing.s) {
                Text("Filament").font(Typography.sectionTitle)
                Card {
                    VStack(alignment: .leading, spacing: Spacing.m) {
                        ForEach(plate.filaments) { filamentRow($0) }
                    }
                }
            }
        }
        if !meta.nozzleDiameters.isEmpty {
            let sizes = meta.nozzleDiameters.map { $0.formatted(.number.precision(.fractionLength(0...2))) }
            Label("Nozzle \(sizes.joined(separator: " / ")) mm", systemImage: "scope")
                .font(Typography.body)
                .foregroundStyle(.secondary)
        }
    }

    private func plateCard(_ plate: PlateMeta) -> some View {
        let isSelected = plate.index == model.selected?.index
        return Button { model.selectedPlate = plate.index } label: {
            VStack(alignment: .leading, spacing: Spacing.xs) {
                PlateThumbnail(data: model.thumbnail(for: plate))
                    .frame(width: thumbSize, height: thumbSize)
                Text("Plate \(plate.index)").font(Typography.cardTitle)
                if plate.sliced {
                    Label(FilesFormat.duration(seconds: plate.predictionSeconds), systemImage: "clock").font(Typography.meta)
                    Label(FilesFormat.weight(grams: plate.weightGrams), systemImage: "scalemass").font(Typography.meta)
                } else {
                    Text("Not sliced").font(Typography.meta).foregroundStyle(.secondary)
                }
                if plate.objectCount > 0 {
                    Text("\(plate.objectCount) parts")
                        .font(Typography.meta).foregroundStyle(.secondary)
                }
            }
            .padding(Spacing.s)
            .frame(minWidth: thumbSize + 2 * Spacing.s, alignment: .leading)
            .cardBackground(radius: Radius.tile)
            .overlay {
                RoundedRectangle(cornerRadius: Radius.tile).strokeBorder(isSelected ? Color.accentColor : .clear, lineWidth: 2)
            }
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(isSelected ? [.isButton, .isSelected] : .isButton)
        .accessibilityLabel(plateSpoken(plate))
        .task { await model.loadThumbnail(for: plate) }
    }

    private func plateSpoken(_ plate: PlateMeta) -> String {
        guard plate.sliced else { return String(localized: "Plate \(plate.index), not sliced") }
        return String(localized: "Plate \(plate.index), \(FilesFormat.duration(seconds: plate.predictionSeconds)), \(FilesFormat.weight(grams: plate.weightGrams))")
    }

    private func filamentRow(_ filament: FilamentMeta) -> some View {
        HStack(spacing: Spacing.m) {
            Circle()
                .fill(filament.rgb.map { Color(red: $0.red, green: $0.green, blue: $0.blue) } ?? .clear)
                .overlay(Circle().strokeBorder(.secondary.opacity(0.5), lineWidth: 1))
                .frame(width: 24, height: 24)
                .accessibilityHidden(true)
            (filament.type.isEmpty ? Text("Unknown") : Text(verbatim: filament.type)).font(Typography.body)
            Spacer()
            Text(verbatim: "\(FilesFormat.weight(grams: filament.usedGrams)) · \(filament.usedMeters.formatted(.number.precision(.fractionLength(0...1)))) m")
                .font(Typography.meta)
                .foregroundStyle(.secondary)
        }
        .accessibilityElement(children: .combine)
    }
}

private struct PlateThumbnail: View {
    let data: Data?

    var body: some View {
        Group {
            if let data, let image = UIImage(data: data) {
                Image(uiImage: image).resizable().scaledToFit()
            } else {
                Image(systemName: "cube.transparent").font(.largeTitle).foregroundStyle(.secondary)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(Palette.cardSurface.color.opacity(0.5), in: .rect(cornerRadius: Radius.chip))
        .accessibilityHidden(true)
    }
}
