import SwiftUI

struct FilesRootView: View {
    /// Requests go through `session.call`, which builds the current client and routes login errors.
    let session: BridgeSession
    @State private var model: FilesModel

    init(session: BridgeSession) {
        self.session = session
        UploadStaging.sweepStale()
        _model = State(initialValue: FilesModel(gateway: SessionFilesGateway(session: session)))
    }

    var body: some View {
        content
            .navigationTitle("Files")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .primaryAction) { MakerWorldToolbarButton(session: session, files: model) }
                ToolbarItem(placement: .primaryAction) { SliceFromFileButton(session: session, files: model) }
                ToolbarItem(placement: .primaryAction) {
                    UploadButton(onPick: { model.startImport($0) },
                                 onError: { model.alertMessage = $0 },
                                 isEnabled: !model.upload.isBusy,
                                 onBlocked: model.canControl ? nil : { model.gateway.requestLogin() })
                }
            }
            .safeAreaInset(edge: .bottom) {
                VStack(spacing: Spacing.s) {
                    if let paused = model.resumable {
                        StatusBanner(role: .warning, message: String(localized: "Uploading \(paused.name) is waiting for login.")) {
                            HStack {
                                Button("Continue uploading") { Task { await model.resumeUpload() } }
                                Button("Cancel", role: .destructive) { model.discardResumable() }
                            }
                            .font(Typography.body)
                        }
                    }
                    if model.upload != .idle {
                        UploadStatusCard(upload: model.upload, onCancel: model.cancelUpload, onDismiss: model.dismissUpload)
                    }
                }
                .padding(.horizontal, Spacing.l)
                .padding(.bottom, Spacing.s)
            }
            .task { await model.load() }
            .confirmationDialog(deleteTitle, isPresented: Binding(get: { model.deleteTarget != nil },
                                                                  set: { if !$0 { model.deleteTarget = nil } }),
                                titleVisibility: .visible) {
                Button("Delete", role: .destructive) { Task { await model.confirmDelete() } }
                Button("Cancel", role: .cancel) {}
            } message: {
                Text("This cannot be undone.")
            }
            .alert("Already exists", isPresented: Binding(get: { model.conflict != nil }, set: { _ in })) {
                Button("Overwrite", role: .destructive) { Task { await model.resolveConflict(overwrite: true) } }
                Button("Cancel", role: .cancel) { Task { await model.resolveConflict(overwrite: false) } }
            } message: {
                if let name = model.conflict?.name {
                    Text("\(name) is already on the printer. Do you want to overwrite it?")
                } else {
                    Text("This file is already on the printer. Do you want to overwrite it?")
                }
            }
            .alert("Something went wrong", isPresented: Binding(get: { model.alertMessage != nil },
                                                           set: { if !$0 { model.alertMessage = nil } })) {
                Button("OK", role: .cancel) {}
            } message: {
                Text(model.alertMessage ?? "")
            }
    }

    private var deleteTitle: String {
        model.deleteTarget.map { String(localized: "Delete \($0.name)?") } ?? String(localized: "Delete file?")
    }

    @ViewBuilder private var content: some View {
        List {
            Section {
                VStack(alignment: .leading, spacing: Spacing.m) {
                    FilesTabStrip(selection: Binding(get: { model.folder }, set: { folder in Task { await model.select(folder) } }))
                    storageChip
                }
                .listRowBackground(Color.clear)
                .listRowInsets(EdgeInsets())
            }
            switch model.phase {
            case .loading where model.files.isEmpty:
                Section { ProgressView("Loading files...").frame(maxWidth: .infinity, minHeight: 120) }
            case .noStorage:
                Section {
                    ContentUnavailableView("USB not connected", systemImage: "externaldrive.badge.xmark",
                                           description: Text("Insert a USB stick in the printer to see and upload files."))
                }
            case .failed(let message):
                Section {
                    ContentUnavailableView {
                        Label("Loading files failed", systemImage: "wifi.exclamationmark")
                    } description: {
                        Text(message)
                    } actions: {
                        Button("Try again") { Task { await model.load() } }
                    }
                }
            default:
                if model.files.isEmpty {
                    Section {
                        ContentUnavailableView("No files", systemImage: "folder",
                                               description: model.folder == .models
                                                   ? Text("Upload a .3mf file to get started.")
                                                   : Text("There are no timelapses on the printer yet."))
                    }
                } else {
                    Section { ForEach(model.files) { row(for: $0) } }
                }
            }
        }
        .refreshable { await model.load() }
    }

    /// The printer reports one storage (USB); shown as a chip like the picker in the reference.
    private var storageChip: some View {
        Label("USB storage", systemImage: "externaldrive")
            .font(Typography.body)
            .padding(.horizontal, Spacing.m).frame(minHeight: 36)
            .background(SettingsColors.fill, in: .rect(cornerRadius: Radius.chip))
            .accessibilityLabel("Storage: USB storage")
    }

    @ViewBuilder private func row(for file: PrinterFile) -> some View {
        Group {
            if file.isModel {
                NavigationLink {
                    FileDetailView(files: model, file: file)
                } label: { FileRow(file: file) }
            } else {
                FileRow(file: file)
            }
        }
        .swipeActions(edge: .trailing) {
            if file.storage.canDelete {
                Button("Delete", systemImage: "trash", role: .destructive) { model.requestDelete(file) }
            }
        }
        .contextMenu {
            if file.storage.canDelete {
                Button("Delete", systemImage: "trash", role: .destructive) { model.requestDelete(file) }
            }
        }
    }
}
