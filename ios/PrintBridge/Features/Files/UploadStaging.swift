import Foundation

/// A picked file copied into the app's temp folder, so the upload no longer depends on the
/// security-scoped URL or on the original staying put.
nonisolated struct StagedUpload: Equatable, Sendable {
    let url: URL
    let name: String
    let size: Int64
    /// Unique folder holding the copy; removed as a whole.
    let directory: URL
}

nonisolated enum UploadStagingError: LocalizedError, Equatable {
    case notThreeMF
    case empty
    case unreadable

    var errorDescription: String? {
        switch self {
        case .notThreeMF: String(localized: "Only .3mf files can be uploaded.")
        case .empty: String(localized: "This file is empty.")
        case .unreadable: String(localized: "The chosen file could not be read.")
        }
    }
}

nonisolated enum UploadStaging {
    static func isThreeMF(name: String) -> Bool {
        let lower = name.lowercased()
        return lower.hasSuffix(".3mf") && lower.count > ".3mf".count
    }

    /// Copies `source` (a document-picker URL) into a fresh temp folder. Runs off the main actor: files can be large.
    @concurrent static func stage(_ source: URL, in root: URL = FileManager.default.temporaryDirectory) async throws -> StagedUpload {
        let name = source.lastPathComponent
        guard isThreeMF(name: name) else { throw UploadStagingError.notThreeMF }
        let scoped = source.startAccessingSecurityScopedResource()
        defer { if scoped { source.stopAccessingSecurityScopedResource() } }
        let directory = root.appending(component: "\(folderPrefix)\(UUID().uuidString)", directoryHint: .isDirectory)
        let copy = directory.appending(component: name)
        do {
            try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
            try FileManager.default.copyItem(at: source, to: copy)
            let size = (try copy.resourceValues(forKeys: [.fileSizeKey]).fileSize).map(Int64.init) ?? 0
            guard size > 0 else {
                try? FileManager.default.removeItem(at: directory)
                throw UploadStagingError.empty
            }
            return StagedUpload(url: copy, name: name, size: size, directory: directory)
        } catch let error as UploadStagingError {
            throw error
        } catch {
            try? FileManager.default.removeItem(at: directory)
            throw UploadStagingError.unreadable
        }
    }

    static let folderPrefix = "printbridge-upload-"

    /// Removes staged copies left behind by an earlier run (killed app, abandoned login).
    static func sweepStale(olderThan age: TimeInterval = 3600, in root: URL = FileManager.default.temporaryDirectory, now: Date = .now) {
        let items = (try? FileManager.default.contentsOfDirectory(at: root, includingPropertiesForKeys: [.contentModificationDateKey])) ?? []
        for item in items where item.lastPathComponent.hasPrefix(folderPrefix) {
            let modified = (try? item.resourceValues(forKeys: [.contentModificationDateKey]))?.contentModificationDate ?? .distantPast
            if now.timeIntervalSince(modified) > age { try? FileManager.default.removeItem(at: item) }
        }
    }

    static func discard(_ staged: StagedUpload) {
        try? FileManager.default.removeItem(at: staged.directory)
    }
}
