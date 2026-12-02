import SwiftUI
import UniformTypeIdentifiers

/// Toolbar button that opens the document picker for a .3mf file.
struct UploadButton: View {
    /// Called with the picked file's (security-scoped) URL.
    let onPick: (URL) -> Void
    let onError: (String) -> Void
    var isEnabled = true
    /// Called instead of opening the picker when the device may not control the printer yet.
    var onBlocked: (() -> Void)?
    @State private var isPicking = false

    static var contentTypes: [UTType] { [UTType(filenameExtension: "3mf") ?? .data] }

    var body: some View {
        Button {
            if let onBlocked { onBlocked() } else { isPicking = true }
        } label: {
            Label("Upload", systemImage: "square.and.arrow.up")
        }
        .disabled(!isEnabled)
        .accessibilityHint("Choose a 3MF file to send to the printer")
        .fileImporter(isPresented: $isPicking, allowedContentTypes: Self.contentTypes) { result in
            switch result {
            case .success(let url): onPick(url)
            case .failure(let error): onError(FilesText.message(for: error) ?? String(localized: "The file could not be chosen."))
            }
        }
    }
}
