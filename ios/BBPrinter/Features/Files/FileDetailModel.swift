import Foundation
import Observation

/// Process-wide PNG cache. `AsyncImage` cannot send the auth headers, so thumbnails go through the client.
nonisolated final class ThumbnailCache: @unchecked Sendable { // NSCache is thread-safe
    static let shared = ThumbnailCache()
    private let cache: NSCache<NSString, NSData> = {
        let cache = NSCache<NSString, NSData>()
        cache.totalCostLimit = 32 * 1024 * 1024
        return cache
    }()

    func data(for key: String) -> Data? { cache.object(forKey: key as NSString) as Data? }
    func store(_ data: Data, for key: String) { cache.setObject(data as NSData, forKey: key as NSString, cost: data.count) }

    /// Includes size and date, so an overwritten file does not show the old thumbnail.
    static func key(dir: FileDirectory, file: PrinterFile, plate: Int) -> String {
        "\(dir.rawValue)/\(file.name)/\(file.size)/\(file.modified?.timeIntervalSince1970 ?? 0)/\(plate)"
    }
}

/// Metadata and plate thumbnails of one 3MF on the printer.
@Observable
final class FileDetailModel {
    enum State: Equatable {
        case loading
        /// The bridge is still copying the file from the printer; `attempt` counts the polls so far.
        case fetching(attempt: Int)
        case ready(FileMeta)
        case failed(String)
    }

    static let maxAttempts = 8
    static let maxThumbnailAttempts = 5

    let file: PrinterFile
    let directory: FileDirectory
    private let gateway: any FilesGateway
    private let sleep: @Sendable (Duration) async throws -> Void
    private let cache: ThumbnailCache

    private(set) var state: State = .loading
    private(set) var thumbnails: [Int: Data] = [:]
    var selectedPlate: Int?
    private var loadingPlates: Set<Int> = []

    init(file: PrinterFile, directory: FileDirectory, gateway: any FilesGateway, cache: ThumbnailCache = .shared,
         sleep: @escaping @Sendable (Duration) async throws -> Void = { try await Task.sleep(for: $0) }) {
        self.file = file
        self.directory = directory
        self.gateway = gateway
        self.cache = cache
        self.sleep = sleep
    }

    var meta: FileMeta? {
        if case .ready(let meta) = state { return meta }
        return nil
    }

    var selected: PlateMeta? {
        guard let meta else { return nil }
        return meta.plates.first { $0.index == selectedPlate } ?? meta.plates.first
    }

    /// Fetches the metadata, retrying with 1, 2, 4... up to 30 s while the bridge reports "fetching".
    func load() async {
        state = .loading
        for attempt in 0..<Self.maxAttempts {
            do {
                let result = try await gateway.call { [file, directory] in
                    try await $0.meta(storage: file.storage, dir: directory, name: file.name)
                }
                if case .ready(let meta) = result {
                    selectedPlate = meta.plates.first { $0.sliced }?.index ?? meta.plates.first?.index
                    state = .ready(meta)
                    return
                }
            } catch is CancellationError {
                return
            } catch BridgeError.tooManyRequests {
                // The bridge limits meta requests; wait and ask again like for "fetching".
            } catch {
                if let message = FilesText.message(for: error) { state = .failed(message) }
                return
            }
            state = .fetching(attempt: attempt + 1)
            do {
                try await sleep(.seconds(FilesFormat.metaBackoff(attempt: attempt)))
            } catch {
                return
            }
        }
        state = .failed(String(localized: "The printer is sending the file too slowly. Try again shortly."))
    }

    func thumbnail(for plate: PlateMeta) -> Data? { thumbnails[plate.index] }

    func loadThumbnail(for plate: PlateMeta) async {
        guard plate.hasThumbnail, thumbnails[plate.index] == nil, loadingPlates.insert(plate.index).inserted else { return }
        defer { loadingPlates.remove(plate.index) }
        let key = ThumbnailCache.key(dir: directory, file: file, plate: plate.index)
        if let cached = cache.data(for: key) {
            thumbnails[plate.index] = cached
            return
        }
        for attempt in 0..<Self.maxThumbnailAttempts {
            do {
                let data = try await gateway.call { [file, directory] in
                    try await $0.thumbnail(storage: file.storage, dir: directory, name: file.name, plate: plate.index)
                }
                cache.store(data, for: key)
                thumbnails[plate.index] = data
                return
            } catch FilesError.notReady, BridgeError.tooManyRequests {
                do { try await sleep(.seconds(FilesFormat.metaBackoff(attempt: attempt))) } catch { return }
            } catch {
                return // a missing thumbnail leaves the placeholder; nothing to tell the user
            }
        }
    }
}
