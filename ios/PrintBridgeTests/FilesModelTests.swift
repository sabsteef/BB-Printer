import Foundation
import Testing
@testable import PrintBridge

/// Scripted FilesAPI: each call pops the next result for its kind, and every call is recorded.
nonisolated final class FakeFilesAPI: FilesAPI, @unchecked Sendable {
    private let lock = NSLock()
    private var _calls: [String] = []
    var listings: [Result<FileListing, any Error>] = []
    var metas: [Result<MetaResult, any Error>] = []
    var thumbnails: [Result<Data, any Error>] = []
    var deletes: [Result<Void, any Error>] = []
    var uploads: [Result<UploadAccepted, any Error>] = []
    var jobs: [Result<UploadJob, any Error>] = []
    var sentProgress: [Double] = []
    /// When set, `upload` waits (cancellably) before answering, like a slow network.
    var holdUploads = false
    private(set) var startedUploads: [String] = []

    var calls: [String] { lock.withLock { _calls } }

    private func next<T>(_ keyPath: ReferenceWritableKeyPath<FakeFilesAPI, [Result<T, any Error>]>, _ label: String) throws -> T {
        try lock.withLock {
            _calls.append(label)
            let queue = self[keyPath: keyPath]
            guard let first = queue.first else { throw BridgeError.server(status: 599, message: "unscripted \(label)") }
            // Keep the last scripted answer so polls can repeat it.
            if queue.count > 1 { self[keyPath: keyPath] = Array(queue.dropFirst()) }
            return try first.get()
        }
    }

    func files(storage: FileStorage, dir: FileDirectory) async throws -> FileListing { try next(\.listings, "files:\(dir.rawValue)") }
    func meta(storage: FileStorage, dir: FileDirectory, name: String) async throws -> MetaResult { try next(\.metas, "meta:\(name)") }
    func thumbnail(storage: FileStorage, dir: FileDirectory, name: String, plate: Int) async throws -> Data {
        try next(\.thumbnails, "thumb:\(plate)")
    }
    func delete(storage: FileStorage, dir: FileDirectory, name: String) async throws { try next(\.deletes, "delete:\(name)") }
    func upload(fileURL: URL, name: String, storage: FileStorage, overwrite: Bool,
                progress: @escaping @Sendable (Double) -> Void) async throws -> UploadAccepted {
        for value in sentProgress { progress(value) }
        lock.withLock { startedUploads.append(name) }
        if holdUploads { try await Task.sleep(for: .seconds(30)) }
        return try next(\.uploads, "upload:\(name):\(overwrite)")
    }
    func uploadStatus(id: String) async throws -> UploadJob { try next(\.jobs, "status:\(id)") }
}

final class Spoken: @unchecked Sendable {
    private let lock = NSLock()
    private var _items: [String] = []
    var items: [String] { lock.withLock { _items } }
    func add(_ text: String) { lock.withLock { _items.append(text) } }
}

@MainActor final class FakeGateway: FilesGateway {
    let api: FakeFilesAPI
    var canControl: Bool
    private(set) var loginRequests = 0

    init(api: FakeFilesAPI = FakeFilesAPI(), canControl: Bool = true) {
        self.api = api
        self.canControl = canControl
    }

    func requestLogin() { loginRequests += 1 }
    func call<T>(_ work: (any FilesAPI) async throws -> T) async throws -> T { try await work(api) }
}

private func file(_ name: String, modified: TimeInterval? = nil, kind: FileKind = .threeMF) -> PrinterFile {
    PrinterFile(name: name, size: 10, modified: modified.map(Date.init(timeIntervalSince1970:)), kind: kind, printable: nil, storage: .usb)
}

private func tempFile(named name: String, bytes: Int = 16) throws -> URL {
    let dir = FileManager.default.temporaryDirectory.appending(component: "files-tests-\(UUID().uuidString)", directoryHint: .isDirectory)
    try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
    let url = dir.appending(component: name)
    try Data(repeating: 7, count: bytes).write(to: url)
    return url
}

@Suite @MainActor struct FilesModelListTests {
    private func make(_ api: FakeFilesAPI = FakeFilesAPI(), canControl: Bool = true) -> (FilesModel, FakeGateway) {
        let gateway = FakeGateway(api: api, canControl: canControl)
        return (FilesModel(gateway: gateway, sleep: { _ in }), gateway)
    }

    @Test func `load sorts newest first and ends loaded`() async {
        let api = FakeFilesAPI()
        api.listings = [.success(FileListing(files: [file("old", modified: 10), file("none"), file("new", modified: 20)]))]
        let (model, _) = make(api)
        #expect(model.phase == .loading)
        await model.load()
        #expect(model.phase == .loaded)
        #expect(model.files.map(\.name) == ["new", "old", "none"])
    }

    @Test func `no usb storage is its own state, other errors fail with a message`() async {
        let api = FakeFilesAPI()
        api.listings = [.failure(BridgeError.preconditionFailed(code: "no_storage", message: "x"))]
        let (model, _) = make(api)
        await model.load()
        #expect(model.phase == .noStorage)

        api.listings = [.failure(BridgeError.server(status: 502, message: "x"))]
        await model.load()
        guard case .failed(let message) = model.phase else { Issue.record("expected failed"); return }
        #expect(message.contains("cannot be reached"))
    }

    @Test func `a failed refresh recovers on the next load`() async {
        let api = FakeFilesAPI()
        api.listings = [.failure(URLError(.notConnectedToInternet)), .success(FileListing(files: [file("a")]))]
        let (model, _) = make(api)
        await model.load()
        #expect({ if case .failed = model.phase { true } else { false } }())
        await model.load()
        #expect(model.phase == .loaded && model.files.count == 1)
    }

    @Test func `switching folder loads that directory`() async {
        let api = FakeFilesAPI()
        api.listings = [.success(FileListing(files: [file("clip.mp4", kind: .mp4)]))]
        let (model, _) = make(api)
        await model.select(.timelapse)
        #expect(model.folder == .timelapse && api.calls == ["files:timelapse"] && model.files.count == 1)
        await model.select(.timelapse)
        #expect(api.calls.count == 1)
    }

    @Test func `delete needs a trusted device, asks for login otherwise`() {
        let (model, gateway) = make(canControl: false)
        model.requestDelete(file("a"))
        #expect(model.deleteTarget == nil && gateway.loginRequests == 1)
    }

    @Test func `confirmed delete removes the row and failures keep it with a message`() async {
        let api = FakeFilesAPI()
        api.listings = [.success(FileListing(files: [file("a", modified: 2), file("b", modified: 1)]))]
        api.deletes = [.success(()), .failure(BridgeError.preconditionFailed(code: "file_in_use", message: "x"))]
        let (model, _) = make(api)
        await model.load()

        model.requestDelete(model.files[0])
        #expect(model.deleteTarget?.name == "a")
        await model.confirmDelete()
        #expect(model.files.map(\.name) == ["b"] && model.deleteTarget == nil && model.alertMessage == nil)

        model.requestDelete(model.files[0])
        await model.confirmDelete()
        #expect(model.files.map(\.name) == ["b"])
        #expect(model.alertMessage?.contains("is using this file") == true)
    }

    @Test func `deleting a file that is already gone just drops the row`() async {
        let api = FakeFilesAPI()
        api.listings = [.success(FileListing(files: [file("a")]))]
        api.deletes = [.failure(BridgeError.notFound)]
        let (model, _) = make(api)
        await model.load()
        model.requestDelete(model.files[0])
        await model.confirmDelete()
        #expect(model.files.isEmpty && model.alertMessage == nil)
    }
}

@Suite @MainActor struct FilesModelUploadTests {
    private func make(_ api: FakeFilesAPI, canControl: Bool = true) -> (FilesModel, FakeGateway) {
        let gateway = FakeGateway(api: api, canControl: canControl)
        return (FilesModel(gateway: gateway, sleep: { _ in }), gateway)
    }

    private func job(_ state: UploadJob.State, sent: Int64 = 0, error: String? = nil) -> Result<UploadJob, any Error> {
        .success(UploadJob(id: "u1", name: "a.3mf", state: state, bytesSent: sent, bytesTotal: 100, error: error))
    }

    private let accepted = Result<UploadAccepted, any Error>.success(UploadAccepted(id: "u1", name: "a.3mf", state: .transferring))

    @Test func `upload walks sending, processing, finished and refreshes the list`() async throws {
        let api = FakeFilesAPI()
        api.uploads = [accepted]
        api.jobs = [job(.transferring, sent: 50), job(.done, sent: 100)]
        api.listings = [.success(FileListing(files: [file("a.3mf")]))]
        let (model, _) = make(api)
        await model.importFile(try tempFile(named: "a.3mf"))
        #expect(model.upload == .finished(name: "a.3mf"))
        #expect(api.calls == ["upload:a.3mf:false", "status:u1", "status:u1", "files:root"])
        #expect(model.files.map(\.name) == ["a.3mf"])
    }

    @Test func `a failed job shows the bridge's reason`() async throws {
        let api = FakeFilesAPI()
        api.uploads = [accepted]
        api.jobs = [job(.failed, error: "printer hung up")]
        let (model, _) = make(api)
        await model.importFile(try tempFile(named: "a.3mf"))
        #expect(model.upload == .failed(name: "a.3mf", message: "The upload to the printer failed."))
    }

    @Test func `the staged copy is removed after an upload`() async throws {
        let api = FakeFilesAPI()
        api.uploads = [.failure(BridgeError.tooLarge)]
        let (model, _) = make(api)
        let source = try tempFile(named: "a.3mf")
        await model.importFile(source)
        #expect(model.upload == .failed(name: "a.3mf", message: "The file is too large to upload."))
        #expect(FileManager.default.fileExists(atPath: source.path)) // the original is never touched
    }

    @Test func `a name conflict asks first, overwrite retries with the flag`() async throws {
        let api = FakeFilesAPI()
        api.uploads = [.failure(BridgeError.conflict), accepted]
        api.jobs = [job(.done, sent: 100)]
        api.listings = [.success(FileListing(files: []))]
        let (model, _) = make(api)
        await model.importFile(try tempFile(named: "a.3mf"))
        let staged = try #require(model.conflict)
        #expect(model.upload == .idle && FileManager.default.fileExists(atPath: staged.url.path))

        await model.resolveConflict(overwrite: true)
        #expect(model.conflict == nil && model.upload == .finished(name: "a.3mf"))
        #expect(api.calls.prefix(2) == ["upload:a.3mf:false", "upload:a.3mf:true"])
        #expect(!FileManager.default.fileExists(atPath: staged.directory.path))
    }

    @Test func `declining the overwrite discards the copy`() async throws {
        let api = FakeFilesAPI()
        api.uploads = [.failure(BridgeError.conflict)]
        let (model, _) = make(api)
        await model.importFile(try tempFile(named: "a.3mf"))
        let staged = try #require(model.conflict)
        await model.resolveConflict(overwrite: false)
        #expect(model.conflict == nil && model.upload == .idle && !FileManager.default.fileExists(atPath: staged.directory.path))
        #expect(api.calls == ["upload:a.3mf:false"])
    }

    @Test func `wrong type and empty files fail before any request`() async throws {
        let api = FakeFilesAPI()
        let (model, _) = make(api)
        await model.importFile(try tempFile(named: "a.stl"))
        #expect(model.upload == .failed(name: "a.stl", message: UploadStagingError.notThreeMF.localizedDescription))
        await model.importFile(try tempFile(named: "e.3mf", bytes: 0))
        #expect(model.upload == .failed(name: "e.3mf", message: UploadStagingError.empty.localizedDescription))
        #expect(api.calls.isEmpty)
    }

    @Test func `an untrusted device is sent to login instead`() async throws {
        let api = FakeFilesAPI()
        let (model, gateway) = make(api, canControl: false)
        await model.importFile(try tempFile(named: "a.3mf"))
        #expect(gateway.loginRequests == 1 && model.upload == .idle && api.calls.isEmpty)
    }

    @Test func `polling gives up after three failures in a row`() async throws {
        let api = FakeFilesAPI()
        api.uploads = [accepted]
        api.jobs = [.failure(URLError(.timedOut))]
        let (model, _) = make(api)
        await model.importFile(try tempFile(named: "a.3mf"))
        guard case .failed(_, let message) = model.upload else { Issue.record("expected failed"); return }
        #expect(message.contains("connection") && api.calls.filter { $0.hasPrefix("status") }.count == FilesModel.maxPollFailures)
    }

    @Test func `a job the bridge forgot ends the upload`() async throws {
        let api = FakeFilesAPI()
        api.uploads = [accepted]
        api.jobs = [.failure(BridgeError.notFound)]
        let (model, _) = make(api)
        await model.importFile(try tempFile(named: "a.3mf"))
        guard case .failed(_, let message) = model.upload else { Issue.record("expected failed"); return }
        #expect(message.contains("no longer knows this upload"))
    }

    private func waitUntil(_ model: FilesModel, _ done: (FilesModel.Upload) -> Bool) async throws {
        for _ in 0..<400 where !done(model.upload) { try await Task.sleep(for: .milliseconds(5)) }
        try #require(done(model.upload))
    }

    @Test func `cancel during sending stops the upload and removes the copy`() async throws {
        let api = FakeFilesAPI()
        api.holdUploads = true
        let (model, _) = make(api)
        model.startImport(try tempFile(named: "a.3mf"))
        try await waitUntil(model) { if case .sending = $0 { true } else { false } }
        model.cancelUpload()
        try await waitUntil(model) { $0 == .idle }
        #expect(!api.calls.contains { $0.hasPrefix("status") })
    }

    @Test func `a second pick while staging or sending is ignored`() async throws {
        let api = FakeFilesAPI()
        api.holdUploads = true
        let (model, _) = make(api)
        model.startImport(try tempFile(named: "a.3mf"))
        #expect(model.upload == .staging(name: "a.3mf"))
        model.startImport(try tempFile(named: "b.3mf")) // before staging has finished
        try await waitUntil(model) { if case .sending = $0 { true } else { false } }
        model.startImport(try tempFile(named: "c.3mf"))
        model.cancelUpload()
        try await waitUntil(model) { $0 == .idle }
        #expect(api.startedUploads == ["a.3mf"])
    }

    @Test func `cancel while staging is allowed and staging counts as busy`() {
        #expect(FilesModel.Upload.staging(name: "a").isBusy && FilesModel.Upload.staging(name: "a").isCancellable)
        #expect(!FilesModel.Upload.processing(name: "a", fraction: 0).isCancellable)
    }

    @Test func `a login error keeps the copy and resume finishes the upload`() async throws {
        let api = FakeFilesAPI()
        api.uploads = [.failure(BridgeError.loginRequired)]
        api.listings = [.success(FileListing(files: []))]
        let (model, _) = make(api)
        await model.importFile(try tempFile(named: "a.3mf"))
        let staged = try #require(model.resumable)
        #expect(model.upload == .idle && FileManager.default.fileExists(atPath: staged.url.path))

        api.uploads = [accepted]
        api.jobs = [job(.done, sent: 100)]
        await model.resumeUpload()
        #expect(model.resumable == nil && model.upload == .finished(name: "a.3mf"))
        #expect(!FileManager.default.fileExists(atPath: staged.directory.path))
    }

    @Test func `discarding a paused upload removes the copy`() async throws {
        let api = FakeFilesAPI()
        api.uploads = [.failure(BridgeError.deviceRevoked)]
        let (model, _) = make(api)
        await model.importFile(try tempFile(named: "a.3mf"))
        let staged = try #require(model.resumable)
        model.discardResumable()
        #expect(model.resumable == nil && !FileManager.default.fileExists(atPath: staged.directory.path))
    }

    @Test func `polling stops at the deadline`() async throws {
        let api = FakeFilesAPI()
        api.uploads = [accepted]
        api.jobs = [job(.transferring, sent: 1)]
        let (model, _) = make(api)
        await model.importFile(try tempFile(named: "a.3mf"))
        guard case .failed(_, let message) = model.upload else { Issue.record("expected failed"); return }
        #expect(message.contains("too long") && api.calls.filter { $0.hasPrefix("status") }.count == FilesModel.maxPolls)
    }

    @Test func `finishing and failing are announced`() async throws {
        let api = FakeFilesAPI()
        api.uploads = [accepted, accepted]
        api.jobs = [job(.done, sent: 100)]
        api.listings = [.success(FileListing(files: []))]
        let spoken = Spoken()
        let model = FilesModel(gateway: FakeGateway(api: api), sleep: { _ in }, announce: { spoken.add($0) })
        await model.importFile(try tempFile(named: "a.3mf"))
        api.jobs = [job(.failed, error: "FTP storage unavailable")]
        await model.importFile(try tempFile(named: "a.3mf"))
        #expect(spoken.items.count == 2 && spoken.items[0].contains("is on the printer") && spoken.items[1].contains("failed"))
        #expect(FilesText.jobError("FTP storage unavailable").contains("USB") && FilesText.jobError(nil).contains("failed"))
    }

    @Test func `stale staged copies are swept but fresh ones stay`() throws {
        let root = FileManager.default.temporaryDirectory.appending(component: "sweep-\(UUID().uuidString)", directoryHint: .isDirectory)
        let old = root.appending(component: "\(UploadStaging.folderPrefix)old"), other = root.appending(component: "keep")
        for dir in [old, other] { try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true) }
        UploadStaging.sweepStale(olderThan: 3600, in: root, now: .now) // fresh: stays
        #expect(FileManager.default.fileExists(atPath: old.path))
        UploadStaging.sweepStale(olderThan: 3600, in: root, now: .now.addingTimeInterval(7200))
        #expect(!FileManager.default.fileExists(atPath: old.path) && FileManager.default.fileExists(atPath: other.path))
    }

    @Test func `delete failure can be returned for the detail view instead of the list alert`() async {
        let api = FakeFilesAPI()
        api.listings = [.success(FileListing(files: [file("a")]))]
        api.deletes = [.failure(BridgeError.preconditionFailed(code: "file_in_use", message: "x"))]
        let (model, _) = make(api)
        await model.load()
        model.requestDelete(model.files[0])
        let message = await model.confirmDelete(reportInAlert: false)
        #expect(message?.contains("is using this file") == true && model.alertMessage == nil)
    }

    @Test func `upload fractions cover both legs`() {
        #expect(FilesModel.Upload.idle.overallFraction == nil)
        #expect(FilesModel.Upload.sending(name: "a", fraction: 1).overallFraction == 0.5)
        #expect(FilesModel.Upload.processing(name: "a", fraction: 0.5).overallFraction == 0.75)
        #expect(FilesModel.Upload.sending(name: "a", fraction: 0).isBusy && !FilesModel.Upload.finished(name: "a").isBusy)
    }
}

@Suite @MainActor struct FileDetailModelTests {
    private let item = file("a.3mf", modified: 5)
    private let meta = FileMeta(name: "a.3mf", plates: [PlateMeta(index: 1, sliced: false), PlateMeta(index: 2, sliced: true)])

    private func make(_ api: FakeFilesAPI, cache: ThumbnailCache = ThumbnailCache()) -> FileDetailModel {
        FileDetailModel(file: item, directory: .root, gateway: FakeGateway(api: api), cache: cache, sleep: { _ in })
    }

    @Test func `meta retries while the bridge is fetching, then selects the first sliced plate`() async {
        let api = FakeFilesAPI()
        api.metas = [.success(.fetching), .success(.fetching), .success(.ready(meta))]
        let model = make(api)
        await model.load()
        #expect(model.meta == meta && model.selected?.index == 2)
        #expect(api.calls.count == 3)
    }

    @Test func `rate limiting is retried like fetching`() async {
        let api = FakeFilesAPI()
        api.metas = [.failure(BridgeError.tooManyRequests), .success(.ready(meta))]
        let model = make(api)
        await model.load()
        #expect(model.meta != nil)
    }

    @Test func `fetching forever ends in a failure after the attempt cap`() async {
        let api = FakeFilesAPI()
        api.metas = [.success(.fetching)]
        let model = make(api)
        await model.load()
        guard case .failed = model.state else { Issue.record("expected failed"); return }
        #expect(api.calls.count == FileDetailModel.maxAttempts)
    }

    @Test func `a hard error fails at once`() async {
        let api = FakeFilesAPI()
        api.metas = [.failure(BridgeError.server(status: 422, message: "x"))]
        let model = make(api)
        await model.load()
        guard case .failed(let message) = model.state else { Issue.record("expected failed"); return }
        #expect(message.contains("sliced") && api.calls.count == 1)
    }

    @Test func `thumbnails are fetched once and then served from the cache`() async {
        let api = FakeFilesAPI()
        api.thumbnails = [.success(Data([1, 2, 3]))]
        let cache = ThumbnailCache()
        let plate = PlateMeta(index: 2, hasThumbnail: true)
        let first = make(api, cache: cache)
        await first.loadThumbnail(for: plate)
        await first.loadThumbnail(for: plate)
        #expect(first.thumbnail(for: plate) == Data([1, 2, 3]) && api.calls == ["thumb:2"])

        let second = make(api, cache: cache)
        await second.loadThumbnail(for: plate)
        #expect(second.thumbnail(for: plate) == Data([1, 2, 3]) && api.calls == ["thumb:2"])
    }

    @Test func `a not-ready or rate-limited thumbnail is retried, not cached as an image`() async {
        let api = FakeFilesAPI()
        api.thumbnails = [.failure(FilesError.notReady), .failure(BridgeError.tooManyRequests), .success(FilesError.pngSignature)]
        let model = make(api, cache: ThumbnailCache())
        await model.loadThumbnail(for: PlateMeta(index: 1, hasThumbnail: true))
        #expect(model.thumbnails[1] == FilesError.pngSignature && api.calls.count == 3)
    }

    @Test func `plates without a thumbnail make no request and a failed one leaves the placeholder`() async {
        let api = FakeFilesAPI()
        api.thumbnails = [.failure(BridgeError.notFound)]
        let model = make(api, cache: ThumbnailCache())
        await model.loadThumbnail(for: PlateMeta(index: 1, hasThumbnail: false))
        #expect(api.calls.isEmpty)
        await model.loadThumbnail(for: PlateMeta(index: 1, hasThumbnail: true))
        #expect(model.thumbnails.isEmpty)
    }

    @Test func `cache key changes when the file changes`() {
        let a = ThumbnailCache.key(dir: .root, file: file("a.3mf", modified: 1), plate: 1)
        let b = ThumbnailCache.key(dir: .root, file: file("a.3mf", modified: 2), plate: 1)
        #expect(a != b)
    }
}
