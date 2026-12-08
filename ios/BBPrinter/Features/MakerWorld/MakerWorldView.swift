import SwiftUI

/// "From MakerWorld": paste a model link, pick a profile, import it into printer storage, then print.
struct MakerWorldView: View {
    @State var model: MakerWorldImportModel
    let files: FilesModel
    @Environment(\.dismiss) private var dismiss
    @State private var importTask: Task<Void, Never>?

    var body: some View {
        NavigationStack {
            Form {
                linkSection
                switch model.phase {
                case .idle, .resolving:
                    EmptyView()
                case .resolved(let found):
                    profilesSection(found)
                case .importing(let title, let fraction, let stage):
                    progressSection(title: title, fraction: fraction, stage: stage)
                case .finished(let file):
                    finishedSection(file)
                case .failed(let message):
                    Section { Label(message, systemImage: "exclamationmark.triangle").foregroundStyle(.red) }
                }
            }
            .navigationTitle("From MakerWorld")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button(model.isImporting ? LocalizedStringKey("Hide") : LocalizedStringKey("Close sheet")) { dismiss() }
                }
            }
        }
        .interactiveDismissDisabled(model.isImporting)
        .onDisappear { importTask?.cancel() }
    }

    private var linkSection: some View {
        Section {
            TextField("https://makerworld.com/...", text: $model.urlText)
                .keyboardType(.URL)
                .textContentType(.URL)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .disabled(model.isImporting)
                .accessibilityLabel("MakerWorld link")
            HStack {
                PasteButton(payloadType: String.self) { strings in
                    guard let first = strings.first else { return }
                    Task { @MainActor in model.urlText = first }
                }
                .labelStyle(.titleAndIcon)
                Spacer()
                Button("Find model") { Task { await model.resolve() } }
                    .buttonStyle(.borderedProminent)
                    .disabled(!model.canResolve)
            }
        } header: {
            Text("Link to a model")
        } footer: {
            Text("Open the model in MakerWorld, copy the address and paste it here. Downloading needs a MakerWorld account (Settings).")
        }
        .overlay { if model.phase == .resolving { ProgressView().accessibilityLabel("Finding model") } }
    }

    @ViewBuilder private func profilesSection(_ found: MakerWorldModel) -> some View {
        Section {
            HStack(spacing: Spacing.m) {
                cover(found.coverURL)
                (found.title.isEmpty ? Text("Model \(found.modelID)") : Text(verbatim: found.title))
                    .font(.headline)
            }
            .accessibilityElement(children: .combine)
        }
        Section("Profile") {
            ForEach(found.profiles) { profile in
                Button {
                    model.selectedInstance = profile.instanceID
                } label: {
                    HStack(spacing: Spacing.m) {
                        cover(profile.coverURL, size: 44)
                        (profile.title.isEmpty ? Text("Profile \(profile.profileID)") : Text(verbatim: profile.title))
                            .foregroundStyle(.primary)
                        Spacer()
                        if model.selectedInstance == profile.instanceID {
                            Image(systemName: "checkmark.circle.fill").foregroundStyle(.tint)
                        }
                    }
                }
                .accessibilityAddTraits(model.selectedInstance == profile.instanceID ? .isSelected : [])
            }
        }
        Section {
            Button("Send to the printer") {
                importTask = Task { await model.startImport() }
            }
            .disabled(model.selectedInstance == nil)
        } footer: {
            Text("Only profiles with a pre-processed file (sliced for the H2D) can be printed this way.")
        }
    }

    @ViewBuilder private func progressSection(title: String, fraction: Double?, stage: String) -> some View {
        Section {
            Text(title).font(.headline)
            if let fraction {
                ProgressView(value: fraction) { Text(stage) }
            } else {
                ProgressView { Text(stage) }
            }
        } footer: {
            Text("You can hide this window; the import continues on the bridge.")
        }
        .accessibilityElement(children: .combine)
    }

    @ViewBuilder private func finishedSection(_ file: PrinterFile) -> some View {
        Section {
            Label("\(file.name) is on the printer", systemImage: "checkmark.circle.fill").foregroundStyle(.green)
            NavigationLink("Print") { FileDetailView(files: files, file: file) }
        }
    }

    @ViewBuilder private func cover(_ url: URL?, size: CGFloat = 64) -> some View {
        AsyncImage(url: url) { image in
            image.resizable().scaledToFill()
        } placeholder: {
            Image(systemName: "cube").foregroundStyle(.secondary)
        }
        .frame(width: size, height: size)
        .clipShape(RoundedRectangle(cornerRadius: Radius.tile))
        .accessibilityHidden(true)
    }
}

/// The toolbar entry on the Files tab: a "+" menu that opens the MakerWorld sheet.
struct MakerWorldToolbarButton: View {
    let session: BridgeSession
    let files: FilesModel
    @State private var presented = false

    var body: some View {
        Menu {
            Button("From MakerWorld", systemImage: "globe") { presented = true }
        } label: {
            Label("More", systemImage: "plus.circle")
        }
        .sheet(isPresented: $presented) {
            MakerWorldView(model: MakerWorldImportModel(gateway: SessionMakerWorldGateway(session: session),
                                                        onFinished: { Task { await files.load() } }),
                           files: files)
        }
    }
}
