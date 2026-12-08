import Foundation
import Observation

/// A downloaded timelapse in the temp folder, ready to play or share.
struct StagedVideo: Identifiable, Equatable {
    let file: PrinterFile
    let url: URL
    var id: URL { url }
    /// AVPlayer plays MP4; an AVI can only be shared (LIVE: which container an H2D writes is unconfirmed).
    var isPlayable: Bool { TimelapseRules.isPlayable(file) }
}

nonisolated enum TimelapseRules {
    static func isPlayable(_ file: PrinterFile) -> Bool { file.kind == .mp4 }

    /// Videos only, newest first; files without a date go last.
    static func videos(from files: [PrinterFile]) -> [PrinterFile] {
        files.filter { $0.kind == .mp4 || $0.kind == .avi }
            .sorted { ($0.modified ?? .distantPast) > ($1.modified ?? .distantPast) }
    }
}

@Observable
final class TimelapseModel {
    enum Phase: Equatable {
        case loading
        case loaded
        case noStorage
        case failed(String)
    }

    private(set) var phase: Phase = .loading
    private(set) var videos: [PrinterFile] = []
    /// Name of the file being downloaded.
    private(set) var downloading: String?
    var staged: StagedVideo? {
        didSet {
            if let old = oldValue, old != staged { DownloadStaging.discard(old.url) }
        }
    }
    var deleteTarget: PrinterFile?
    var alertMessage: String?

    let gateway: any ExtrasGateway
    private static let storage = FileStorage.usb

    init(gateway: any ExtrasGateway) { self.gateway = gateway }

    isolated deinit { if let staged { DownloadStaging.discard(staged.url) } }

    func load() async {
        do {
            let listing = try await gateway.call { try await $0.files(storage: Self.storage, dir: .timelapse) }
            videos = TimelapseRules.videos(from: listing.files)
            phase = .loaded
        } catch {
            if FilesText.isNoStorage(error) {
                phase = .noStorage
            } else if let text = ExtrasText.message(for: error) {
                phase = .failed(text)
            }
        }
    }

    func open(_ file: PrinterFile) async {
        guard downloading == nil else { return }
        downloading = file.name
        defer { downloading = nil }
        do {
            let url = try await gateway.call { try await $0.download(storage: Self.storage, dir: .timelapse, name: file.name) }
            staged = StagedVideo(file: file, url: url)
        } catch {
            alertMessage = ExtrasText.message(for: error)
        }
    }

    func requestDelete(_ file: PrinterFile) {
        guard gateway.canControl else { return gateway.requestLogin() }
        deleteTarget = file
    }

    func confirmDelete() async {
        guard let file = deleteTarget else { return }
        deleteTarget = nil
        do {
            try await gateway.call { try await $0.delete(storage: Self.storage, dir: .timelapse, name: file.name) }
            videos = videos.filter { $0.name != file.name }
        } catch BridgeError.notFound {
            videos = videos.filter { $0.name != file.name }
        } catch {
            alertMessage = ExtrasText.message(for: error)
        }
    }
}
