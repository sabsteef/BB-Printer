import SwiftUI

struct ModelDetailView: View {
    @State var model: ModelDetailModel
    let title: String
    let session: BridgeSession
    let files: FilesModel
    @State private var printing: PrintRequest?
    @State private var presentingAccount = false
    @State private var slicerOn = false
    @State private var slicing: SliceRequestItem?

    var body: some View {
        ScrollView {
            Group {
                switch model.phase {
                case .loading:
                    ProgressView("Loading model").frame(maxWidth: .infinity).padding(Spacing.xl)
                case .failed(let message, let needsAccount):
                    ModelsNotice(symbol: needsAccount ? "person.crop.circle.badge.exclamationmark" : "wifi.exclamationmark", title: message,
                                 actionTitle: needsAccount ? String(localized: "Sign in to MakerWorld") : String(localized: "Try again")) {
                        if needsAccount { presentingAccount = true } else { Task { await model.load() } }
                    }
                    .padding(Spacing.l)
                case .loaded(let detail):
                    ModelDetailContent(detail: detail, selectedInstance: model.selectedInstance) { model.selectedInstance = $0 }
                }
            }
            .padding(.bottom, Spacing.l)
        }
        .background(Color(.systemGroupedBackground))
        .navigationTitle(title)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if let detail = model.detail {
                ToolbarItem(placement: .primaryAction) {
                    Button { Task { await model.toggleFavorite() } } label: {
                        Label(detail.favorited ? LocalizedStringKey("Remove from favorites") : LocalizedStringKey("Add to favorites"), systemImage: detail.favorited ? "heart.fill" : "heart")
                    }
                    .disabled(model.isTogglingFavorite)
                }
            }
        }
        .safeAreaInset(edge: .bottom) { if let detail = model.detail { printBar(detail) } }
        .sheet(item: $printing) { request in
            ModelPrintSheet(request: request, files: files)
        }
        .sheet(isPresented: $presentingAccount) {
            ModelsAccountSheet(model: ModelsAccountModel(gateway: model.gateway)) { Task { await model.load() } }
        }
        .alert("Favorite", isPresented: Binding(get: { model.favoriteError != nil }, set: { _ in })) {
            Button("OK") {}
        } message: { Text(model.favoriteError ?? "") }
        .sheet(item: $slicing) { item in
            SliceFlowView(source: item.source, title: item.title, plates: item.plates,
                          gateway: SessionSliceGateway(session: session), files: files)
        }
        .task { if case .loading = model.phase { await model.load() } }
        .task { slicerOn = (try? await session.call { try await $0.info().slicer }) == true }
    }

    private func printBar(_ detail: ModelDetail) -> some View {
        let profile = model.selectedProfile
        let useSlicer = ModelDetailModel.usesSlicer(slicerOn: slicerOn)
        let blocker = useSlicer ? nil : profile.flatMap(ModelDetailModel.printBlocker)
        return VStack(spacing: Spacing.xs) {
            if let blocker {
                Text(blocker).font(Typography.meta).foregroundStyle(.secondary).multilineTextAlignment(.center)
            }
            Button {
                guard let profile else { return }
                if useSlicer {
                    guard session.isTrusted else { return session.requestLogin() }
                    slicing = SliceRequestItem(source: .makerWorld(instanceID: profile.instanceID), title: detail.title,
                                               plates: SliceRules.plates(for: profile))
                    return
                }
                printing = PrintRequest(
                    model: MakerWorldImportModel(gateway: SessionMakerWorldGateway(session: session), onFinished: { Task { await files.load() } }),
                    title: detail.title, instanceID: profile.instanceID)
            } label: {
                (useSlicer ? Label("Slice and print", systemImage: "scissors") : Label("Print", systemImage: "printer"))
                    .frame(maxWidth: .infinity, minHeight: Size.touchTarget)
            }
            .buttonStyle(.borderedProminent)
            .buttonBorderShape(.roundedRectangle(radius: 10))
            .disabled(profile == nil || blocker != nil)
        }
        .padding(Spacing.l)
        .background(.bar)
    }
}

/// One "Slice and print" tap: what to slice.
struct SliceRequestItem: Identifiable {
    let id = UUID()
    let source: SliceSource
    let title: String
    let plates: [SlicePlate]
}

/// One "Printen" tap: the import model that follows it and what to import.
struct PrintRequest: Identifiable {
    let id = UUID()
    let model: MakerWorldImportModel
    let title: String
    let instanceID: Int64
}

/// Follows the import of one profile into printer storage, then hands the file to the existing print sheet.
struct ModelPrintSheet: View {
    let request: PrintRequest
    let files: FilesModel
    private var model: MakerWorldImportModel { request.model }
    @Environment(\.dismiss) private var dismiss
    @State private var task: Task<Void, Never>?

    var body: some View {
        NavigationStack {
            Form {
                switch model.phase {
                case .importing(let title, let fraction, let stage):
                    Section {
                        Text(title).font(.headline)
                        if let fraction { ProgressView(value: fraction) { Text(stage) } } else { ProgressView { Text(stage) } }
                    } footer: {
                        Text("You can close this window; the import continues on the bridge.")
                    }
                case .finished(let file):
                    Section {
                        Label("\(file.name) is on the printer", systemImage: "checkmark.circle.fill").foregroundStyle(.green)
                        NavigationLink("Print") { FileDetailView(files: files, file: file) }
                    }
                case .failed(let message):
                    Section { Label(message, systemImage: "exclamationmark.triangle").foregroundStyle(.red) }
                    Section { Button("Try again") { start() } }
                default:
                    Section { ProgressView("Preparing") }
                }
            }
            .navigationTitle("Print")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Close sheet") { dismiss() } } }
        }
        .onAppear { if task == nil { start() } }
        .onDisappear { task?.cancel() }
    }

    private func start() {
        task = Task { await model.importProfile(title: request.title, instanceID: request.instanceID) }
    }
}
