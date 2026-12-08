import SwiftUI

/// Progress / result of the current upload.
struct UploadStatusCard: View {
    let upload: FilesModel.Upload
    let onCancel: () -> Void
    let onDismiss: () -> Void

    var body: some View {
        switch upload {
        case .idle:
            EmptyView()
        case .staging(let name):
            progress(name: name, phase: String(localized: "Preparing file"), cancellable: true)
        case .sending(let name, _):
            progress(name: name, phase: String(localized: "Sending to the bridge"), cancellable: true)
        case .processing(let name, _):
            progress(name: name, phase: String(localized: "Sending to the printer"), cancellable: false)
        case .finished(let name):
            StatusBanner(role: .success, message: String(localized: "\(name) is on the printer.")) { dismissButton }
        case .failed(let name, let message):
            StatusBanner(role: .error, message: String(localized: "Uploading \(name) failed. \(message)")) { dismissButton }
        }
    }

    private var dismissButton: some View {
        Button("Dismiss", action: onDismiss)
            .font(Typography.body)
            .frame(minHeight: Size.touchTarget, alignment: .leading)
    }

    private func progress(name: String, phase: String, cancellable: Bool) -> some View {
        let fraction = upload.overallFraction ?? 0
        return Card {
            VStack(alignment: .leading, spacing: Spacing.s) {
                Text(name).font(Typography.cardTitle).lineLimit(2)
                ProgressView(value: fraction)
                    .accessibilityLabel("Upload of \(name)")
                    .accessibilityValue("\(Int(fraction * 100)) percent, \(phase)")
                HStack {
                    Text("\(phase) · \(Int(fraction * 100))%")
                        .font(Typography.meta)
                        .foregroundStyle(.secondary)
                    Spacer()
                    if cancellable {
                        Button("Cancel", role: .cancel, action: onCancel)
                            .font(Typography.body)
                            .frame(minHeight: Size.touchTarget)
                    }
                }
            }
        }
    }
}
