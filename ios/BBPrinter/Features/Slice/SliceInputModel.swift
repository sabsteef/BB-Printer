import Foundation
import Observation
import UniformTypeIdentifiers

/// Picks an STL or 3MF from Files, copies it into temp storage and uploads it as slicer input.
@Observable
final class SliceInputModel {
    enum Phase: Equatable {
        case idle
        case uploading(name: String, fraction: Double?)
        case ready(SliceInput)
        case failed(String)
    }

    static var contentTypes: [UTType] {
        [UTType(filenameExtension: "stl") ?? .data, UTType(filenameExtension: "3mf") ?? .data]
    }

    static func isSliceable(name: String) -> Bool {
        let lower = name.lowercased()
        return (lower.hasSuffix(".stl") || lower.hasSuffix(".3mf")) && lower.count > 4
    }

    private let gateway: any SliceGateway
    private(set) var phase: Phase = .idle

    init(gateway: any SliceGateway) { self.gateway = gateway }

    var isBusy: Bool { if case .uploading = phase { true } else { false } }

    func dismissFailure() { if case .failed = phase { phase = .idle } }
    func consumeReady() { if case .ready = phase { phase = .idle } }

    func pick(_ url: URL) async {
        guard !isBusy else { return }
        guard gateway.canControl else { return gateway.requestLogin() }
        let name = url.lastPathComponent
        guard Self.isSliceable(name: name) else {
            phase = .failed(String(localized: "Only .stl and .3mf files can be sliced."))
            return
        }
        phase = .uploading(name: name, fraction: nil)
        let staged: StagedUpload
        do {
            staged = try await Self.stage(url)
        } catch {
            phase = .failed((error as? LocalizedError)?.errorDescription ?? String(localized: "The chosen file could not be read."))
            return
        }
        defer { UploadStaging.discard(staged) }
        do {
            let input = try await gateway.call { [self] api in
                try await api.uploadSliceInput(fileURL: staged.url, name: staged.name) { fraction in
                    Task { @MainActor in self.setFraction(fraction, name: staged.name) }
                }
            }
            phase = .ready(input)
        } catch is CancellationError {
            phase = .idle
        } catch {
            if (error as? BridgeError)?.requiresLogin == true { gateway.requestLogin() }
            phase = .failed(SliceText.message(for: error))
        }
    }

    private func setFraction(_ fraction: Double, name: String) {
        if case .uploading = phase { phase = .uploading(name: name, fraction: fraction) }
    }

    /// Copies the picked file next to the other staged uploads (swept by `UploadStaging.sweepStale`).
    @concurrent private static func stage(_ source: URL) async throws -> StagedUpload {
        let scoped = source.startAccessingSecurityScopedResource()
        defer { if scoped { source.stopAccessingSecurityScopedResource() } }
        let directory = FileManager.default.temporaryDirectory
            .appending(component: "\(UploadStaging.folderPrefix)\(UUID().uuidString)", directoryHint: .isDirectory)
        let copy = directory.appending(component: source.lastPathComponent)
        do {
            try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
            try FileManager.default.copyItem(at: source, to: copy)
            let size = (try copy.resourceValues(forKeys: [.fileSizeKey]).fileSize).map(Int64.init) ?? 0
            guard size > 0 else {
                try? FileManager.default.removeItem(at: directory)
                throw UploadStagingError.empty
            }
            return StagedUpload(url: copy, name: source.lastPathComponent, size: size, directory: directory)
        } catch let error as UploadStagingError {
            throw error
        } catch {
            try? FileManager.default.removeItem(at: directory)
            throw UploadStagingError.unreadable
        }
    }
}
