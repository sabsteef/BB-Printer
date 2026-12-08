import SwiftUI

struct SkipObjectsSheet: View {
    @State private var model: SkipObjectsModel
    @State private var confirming = false
    @Environment(\.dismiss) private var dismiss

    init(gateway: any ExtrasGateway) { _model = State(initialValue: SkipObjectsModel(gateway: gateway)) }

    var body: some View {
        NavigationStack {
            content
                .navigationTitle("Skip objects")
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) { Button("Close sheet") { dismiss() } }
                    ToolbarItem(placement: .confirmationAction) {
                        Button("Skip") { confirming = true }.disabled(!model.canConfirm)
                    }
                }
        }
        .task { await model.load() }
        .confirmationDialog("Skip the selected objects?", isPresented: $confirming, titleVisibility: .visible) {
            Button("Skip objects", role: .destructive) { Task { if await model.skip() { dismiss() } } }
        } message: {
            Text("Skipped objects cannot be resumed.")
        }
        .alert("Skip objects", isPresented: Binding(get: { model.message != nil }, set: { if !$0 { model.message = nil } })) {
            Button("OK", role: .cancel) {}
        } message: { Text(model.message ?? "") }
    }

    @ViewBuilder private var content: some View {
        switch model.phase {
        case .loading, .done: ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
        case .failed(let text):
            ContentUnavailableView {
                Label("No objects", systemImage: "cube")
            } description: { Text(text) } actions: { Button("Try again") { Task { await model.load() } } }
        case .loaded:
            List {
                Section {
                    ForEach(model.objects) { object in
                        row(object)
                    }
                } footer: {
                    if model.wouldSkipAll { Text("To skip every object, stop the print instead.") }
                }
            }
        }
    }

    private func row(_ object: JobObject) -> some View {
        let isSelected = model.selected.contains(object.id)
        return Button { model.toggle(object.id) } label: {
            HStack {
                Text(object.name)
                Spacer()
                if object.skipped {
                    Text("Skipped").font(.caption).foregroundStyle(.secondary)
                } else {
                    Image(systemName: isSelected ? "checkmark.circle.fill" : "circle")
                        .foregroundStyle(isSelected ? Color.accentColor : .secondary)
                }
            }
            .contentShape(.rect)
        }
        .foregroundStyle(.primary)
        .disabled(object.skipped)
        .accessibilityAddTraits(isSelected ? .isSelected : [])
    }
}
