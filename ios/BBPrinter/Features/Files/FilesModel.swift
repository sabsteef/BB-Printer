import Foundation
import Observation
import UIKit

/// The list of files on the printer's USB storage, plus delete and upload.
@Observable
final class FilesModel {
    enum Folder: String, CaseIterable, Identifiable {
        case timelapse, models
        var id: String { rawValue }
        var title: String { self == .timelapse ? String(localized: "Timelapse") : String(localized: "Models") }
        var directory: FileDirectory { self == .timelapse ? .timelapse : .root }
    }

    enum Phase: Equatable {
        case loading
        case loaded
        /// The printer has no USB storage (or it is not mounted).
        case noStorage
        case failed(String)
    }

    enum Upload: Equatable {
        case idle
        /// Copying the picked file into the app's temp folder.
        case staging(name: String)
        /// Phone to bridge; `fraction` is 0...1 of that leg.
        case sending(name: String, fraction: Double)
        /// Bridge to printer; `fraction` is 0...1 of that leg.
        case processing(name: String, fraction: Double)
        case finished(name: String)
        case failed(name: String, message: String)

        /// The phone-side legs can be cancelled; once the printer transfer runs it is the bridge's.
        var isCancellable: Bool {
            switch self {
            case .staging, .sending: true
            default: false
            }
        }

        var isBusy: Bool {
            switch self {
            case .staging, .sending, .processing: true
            default: false
            }
        }

        /// 0...1 over both legs, nil when nothing is running.
        var overallFraction: Double? {
            switch self {
            case .sending(_, let f): FilesFormat.overall(send: f, transfer: 0)
            case .processing(_, let f): FilesFormat.overall(send: 1, transfer: f)
            default: nil
            }
        }
    }

    static let storage = FileStorage.usb
    static let pollInterval = Duration.seconds(1)
    static let maxPollFailures = 3
    /// The bridge gives an upload 15 minutes; stop following it a little after that.
    static let maxPolls = 17 * 60

    private(set) var phase: Phase = .loading
    private(set) var files: [PrinterFile] = []
    private(set) var upload: Upload = .idle
    private(set) var folder: Folder = .models
    /// Staged file kept after a "log in again" error; `resumeUpload()` continues it.
    private(set) var resumable: StagedUpload?
    /// Set when the name already exists on the printer: the user decides whether to overwrite.
    private(set) var conflict: StagedUpload?
    var deleteTarget: PrinterFile?
    var alertMessage: String?

    let gateway: any FilesGateway
    private let sleep: @Sendable (Duration) async throws -> Void
    private let announce: (String) -> Void
    private var uploadTask: Task<Void, Never>?

    init(gateway: any FilesGateway,
         sleep: @escaping @Sendable (Duration) async throws -> Void = { try await Task.sleep(for: $0) },
         announce: @escaping (String) -> Void = { UIAccessibility.post(notification: .announcement, argument: $0) }) {
        self.gateway = gateway
        self.sleep = sleep
        self.announce = announce
    }

    isolated deinit { uploadTask?.cancel() }

    var canControl: Bool { gateway.canControl }

    // MARK: - List

    func load() async {
        let requested = folder
        if files.isEmpty { phase = .loading }
        do {
            let listing = try await gateway.call { try await $0.files(storage: Self.storage, dir: requested.directory) }
            guard requested == folder else { return }
            files = Self.sorted(listing.files)
            phase = .loaded
        } catch {
            guard requested == folder, !(error is CancellationError) else { return }
            if FilesText.isNoStorage(error), requested.directory == .root, await loadInternal() {
                return
            }
            if FilesText.isNoStorage(error) {
                files = []
                phase = .noStorage
            } else if let message = FilesText.message(for: error) {
                phase = .failed(message)
            }
        }
    }

    /// Without SD/USB the bridge keeps its own list of files it put on the printer's internal storage.
    /// Returns false when that is unavailable too, so the caller shows "no storage".
    private func loadInternal() async -> Bool {
        let requested = folder
        guard let listing = try? await gateway.call({ try await $0.files(storage: .emmc, dir: .root) }),
              requested == folder else { return false }
        files = Self.sorted(listing.files.map { $0.stored(in: .emmc) })
        phase = .loaded
        return true
    }

    func select(_ newFolder: Folder) async {
        guard newFolder != folder else { return }
        folder = newFolder
        files = []
        await load()
    }

    /// Newest first; files without a date go last.
    static func sorted(_ files: [PrinterFile]) -> [PrinterFile] {
        files.sorted {
            switch ($0.modified, $1.modified) {
            case let (a?, b?) where a != b: a > b
            case (_?, nil): true
            case (nil, _?): false
            default: $0.name.localizedStandardCompare($1.name) == .orderedAscending
            }
        }
    }

    // MARK: - Delete

    func requestDelete(_ file: PrinterFile) {
        guard gateway.canControl else { return gateway.requestLogin() }
        deleteTarget = file
    }

    /// Deletes `deleteTarget`. Failures are shown in the list's alert unless `reportInAlert` is false; the text is returned either way.
    @discardableResult
    func confirmDelete(reportInAlert: Bool = true) async -> String? {
        guard let file = deleteTarget else { return nil }
        deleteTarget = nil
        let dir = folder.directory
        do {
            try await gateway.call { try await $0.delete(storage: Self.storage, dir: dir, name: file.name) }
            files = files.filter { $0.name != file.name }
        } catch BridgeError.notFound {
            files = files.filter { $0.name != file.name } // already gone
        } catch {
            let message = FilesText.message(for: error)
            if reportInAlert { alertMessage = message }
            return message
        }
        return nil
    }

    // MARK: - Upload

    /// Entry point for the picker: marks the upload busy at once (so a second pick is refused), then works in the background.
    func startImport(_ url: URL) {
        guard begin(url) else { return }
        uploadTask = Task { await performImport(url) }
    }

    func importFile(_ url: URL) async {
        guard begin(url) else { return }
        await performImport(url)
    }

    private func begin(_ url: URL) -> Bool {
        guard !upload.isBusy, conflict == nil else { return false }
        guard gateway.canControl else {
            gateway.requestLogin()
            return false
        }
        discardResumable()
        upload = .staging(name: url.lastPathComponent)
        return true
    }

    private func performImport(_ url: URL) async {
        let staged: StagedUpload
        do {
            staged = try await UploadStaging.stage(url)
        } catch {
            conclude(FilesText.message(for: error).map { .failed(name: url.lastPathComponent, message: $0) } ?? .idle)
            return
        }
        if Task.isCancelled {
            UploadStaging.discard(staged)
            upload = .idle
            return
        }
        await run(staged, overwrite: false)
    }

    /// Answer to the "already exists" question.
    func resolveConflict(overwrite: Bool) async {
        guard let staged = conflict else { return }
        conflict = nil
        if overwrite {
            await run(staged, overwrite: true)
        } else {
            UploadStaging.discard(staged)
            upload = .idle
        }
    }

    /// Continues an upload that stopped for a login.
    func resumeUpload() async {
        guard let staged = resumable, !upload.isBusy else { return }
        guard gateway.canControl else { return gateway.requestLogin() }
        resumable = nil
        await run(staged, overwrite: false)
    }

    func discardResumable() {
        if let staged = resumable { UploadStaging.discard(staged) }
        resumable = nil
    }

    func cancelUpload() { if upload.isCancellable { uploadTask?.cancel() } }
    func dismissUpload() { if !upload.isBusy { upload = .idle } }

    private func conclude(_ result: Upload) {
        upload = result
        switch result {
        case .finished(let name): announce(String(localized: "\(name) is on the printer."))
        case .failed(let name, let message): announce(String(localized: "Uploading \(name) failed. \(message)"))
        default: break
        }
    }

    private func run(_ staged: StagedUpload, overwrite: Bool) async {
        var keepStaged = false
        defer { if !keepStaged { UploadStaging.discard(staged) } }
        upload = .sending(name: staged.name, fraction: 0)
        do {
            let accepted = try await gateway.call { api in
                try await api.upload(fileURL: staged.url, name: staged.name, storage: Self.storage, overwrite: overwrite,
                                     progress: { fraction in Task { @MainActor in self.noteSent(fraction, name: staged.name) } })
            }
            try await poll(accepted.id, name: staged.name)
        } catch BridgeError.conflict {
            keepStaged = true
            conflict = staged
            upload = .idle
        } catch let error as BridgeError where error.requiresLogin {
            // The login sheet is open; keep the copy so the upload can go on afterwards.
            keepStaged = true
            resumable = staged
            upload = .idle
        } catch {
            conclude(FilesText.message(for: error).map { .failed(name: staged.name, message: $0) } ?? .idle)
        }
    }

    /// Progress only moves forward, even when updates arrive out of order.
    private func noteSent(_ fraction: Double, name: String) {
        if case .sending(_, let current) = upload, fraction > current { upload = .sending(name: name, fraction: fraction) }
    }

    /// Follows the bridge's job until it is done or failed. Gives up after a few failed polls in a row, or after the deadline.
    private func poll(_ id: String, name: String) async throws {
        upload = .processing(name: name, fraction: 0)
        var failures = 0
        for _ in 0..<Self.maxPolls {
            do {
                let job = try await gateway.call { try await $0.uploadStatus(id: id) }
                failures = 0
                switch job.state {
                case .done:
                    conclude(.finished(name: name))
                    if folder == .models { await load() }
                    return
                case .failed:
                    conclude(.failed(name: name, message: FilesText.jobError(job.error)))
                    return
                default:
                    if case .processing(_, let current) = upload { upload = .processing(name: name, fraction: max(current, job.fraction)) }
                }
            } catch is CancellationError {
                throw CancellationError()
            } catch BridgeError.notFound {
                conclude(.failed(name: name, message: String(localized: "The bridge no longer knows this upload. Check the list and try again.")))
                return
            } catch let error as BridgeError where error.requiresLogin {
                throw error
            } catch {
                failures += 1
                if failures >= Self.maxPollFailures { throw error }
            }
            try await sleep(Self.pollInterval)
        }
        conclude(.failed(name: name, message: String(localized: "The upload is taking too long. Check the list on the printer and try again.")))
    }
}
