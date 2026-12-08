import SwiftUI

/// Files toolbar button: pick an STL or 3MF, upload it as slicer input and open the slice flow.
struct SliceFromFileButton: View {
    let session: BridgeSession
    let files: FilesModel
    @State private var model: SliceInputModel
    @State private var isPicking = false
    @State private var flow: SliceInput?
    @State private var slicerOn = false

    init(session: BridgeSession, files: FilesModel) {
        self.session = session
        self.files = files
        _model = State(initialValue: SliceInputModel(gateway: SessionSliceGateway(session: session)))
    }

    var body: some View {
        Group {
            if slicerOn {
                Button { isPicking = true } label: {
                    if model.isBusy { ProgressView() } else { Label("Slice and print", systemImage: "scissors") }
                }
                .disabled(model.isBusy)
                .accessibilityHint("Choose an STL or 3MF file to slice on the NAS")
            }
        }
        .task { slicerOn = (try? await session.call { try await $0.info().slicer }) == true }
        .fileImporter(isPresented: $isPicking, allowedContentTypes: SliceInputModel.contentTypes) { result in
            switch result {
            case .success(let url): Task { await model.pick(url) }
            case .failure: break
            }
        }
        .onChange(of: model.phase) { _, phase in
            if case .ready(let input) = phase { flow = input; model.consumeReady() }
        }
        .sheet(item: $flow) { input in
            SliceFlowView(source: .input(id: input.id), title: input.name, plates: input.plates,
                          gateway: SessionSliceGateway(session: session), files: files)
        }
        .alert("Upload for slicing failed", isPresented: Binding(get: { if case .failed = model.phase { true } else { false } },
                                                                   set: { if !$0 { model.dismissFailure() } })) {
            Button("OK", role: .cancel) {}
        } message: {
            if case .failed(let message) = model.phase { Text(message) }
        }
    }
}

extension SliceInput: Identifiable {}
