import SwiftUI

/// The whole "Slice and print" sheet: setup, then progress, then the print flow of the sliced file.
struct SliceFlowView: View {
    @State private var setup: SliceSetupModel
    @State private var progress: SliceProgressModel?
    let files: FilesModel
    private let gateway: any SliceGateway
    @Environment(\.dismiss) private var dismiss

    init(source: SliceSource, title: String, plates: [SlicePlate], gateway: any SliceGateway, files: FilesModel) {
        _setup = State(initialValue: SliceSetupModel(source: source, title: title, plates: plates, gateway: gateway))
        self.gateway = gateway
        self.files = files
    }

    var body: some View {
        NavigationStack {
            Group {
                if let progress {
                    SliceProgressView(model: progress, files: files, onChangeSetup: backToSetup, onClose: { dismiss() })
                } else {
                    SliceSetupView(model: setup)
                }
            }
            .navigationTitle("Slice and print")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Close sheet") { dismiss() }.disabled(progress.map { !$0.isFinished } ?? false)
                }
            }
        }
        .onChange(of: setup.submission) { _, submission in
            if case .started(let id) = submission {
                progress = SliceProgressModel(sliceID: id, title: setup.title, gateway: gateway,
                                              choices: setup.choices, trays: setup.trays,
                                              onDone: { [setup] in setup.rememberPlate() })
            }
        }
    }

    private func backToSetup() {
        progress = nil
        setup.resetSubmission()
    }
}
