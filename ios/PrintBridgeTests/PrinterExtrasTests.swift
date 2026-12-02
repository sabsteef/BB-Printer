import Foundation
import Testing
@testable import PrintBridge

nonisolated final class FakeExtrasAPI: ExtrasAPI, @unchecked Sendable {
    private let lock = NSLock()
    private var _calls: [String] = []
    var optionsResult: Result<PrinterOptions, any Error> = .success(PrinterOptions(options: [], calibrations: []))
    var setOptionResult: Result<Void, any Error> = .success(())
    var calibrationResult: Result<Void, any Error> = .success(())
    var objectsResult: Result<JobObjects, any Error> = .success(JobObjects(job: "", plate: 1, objects: []))
    var skipResult: Result<Void, any Error> = .success(())
    var historyResult: Result<HistoryList, any Error> = .success(HistoryList(entries: []))
    var listing: Result<FileListing, any Error> = .success(FileListing(files: []))
    var deleteResult: Result<Void, any Error> = .success(())
    var downloadResult: Result<URL, any Error> = .failure(BridgeError.notFound)

    var calls: [String] { lock.withLock { _calls } }
    private func record(_ s: String) { lock.withLock { _calls.append(s) } }

    func options() async throws -> PrinterOptions { record("options"); return try optionsResult.get() }
    /// Like a real printer, a sent setting shows up in the next read; false simulates a printer that ignores it.
    var applies = true
    func setOption(_ key: String, enabled: Bool) async throws {
        record("set:\(key):\(enabled)")
        try setOptionResult.get()
        if applies, case .success(let current) = optionsResult {
            optionsResult = .success(PrinterOptions(options: current.options.map { $0.key == key ? PrinterOption(key: key, enabled: enabled) : $0 },
                                                    calibrations: current.calibrations))
        }
    }
    func startCalibration(_ kind: String) async throws { record("calibrate:\(kind)"); try calibrationResult.get() }
    var amsResult: Result<AMSSettings, any Error> = .success(AMSSettings())
    var cameraResult: Result<CameraSettings, any Error> = .success(CameraSettings())
    var settingResult: Result<Void, any Error> = .success(())
    func amsSettings() async throws -> AMSSettings { record("ams"); return try amsResult.get() }
    func setAMSSettings(_ s: AMSSettingsRequest) async throws {
        record("ams:\(s.startupRead):\(s.trayRead):\(s.remainCalibrate)")
        try settingResult.get()
        if applies { amsResult = .success(AMSSettings(startupRead: s.startupRead, trayRead: s.trayRead, remainCalibrate: s.remainCalibrate)) }
    }
    func cameraSettings() async throws -> CameraSettings { record("camera"); return try cameraResult.get() }
    func changeCamera(_ change: CameraChange) async throws { record("cam:\(change)"); try settingResult.get() }
    var safetyResult: Result<SafetySettings, any Error> = .success(SafetySettings())
    func safetySettings() async throws -> SafetySettings { record("safety"); return try safetyResult.get() }
    func setDoorMode(_ mode: DoorMode) async throws {
        record("door:\(mode.rawValue)")
        try settingResult.get()
        if applies, case .success(var current) = safetyResult {
            current.door.mode = mode
            safetyResult = .success(current)
        }
    }
    func jobObjects() async throws -> JobObjects { record("objects"); return try objectsResult.get() }
    func skipObjects(ids: [Int]) async throws { record("skip:\(ids.map(String.init).joined(separator: ","))"); try skipResult.get() }
    func history() async throws -> HistoryList { record("history"); return try historyResult.get() }
    func historyThumbnail(id: String) async throws -> Data { record("thumb:\(id)"); throw BridgeError.notFound }
    func files(storage: FileStorage, dir: FileDirectory) async throws -> FileListing { record("files:\(dir.rawValue)"); return try listing.get() }
    func delete(storage: FileStorage, dir: FileDirectory, name: String) async throws { record("delete:\(name)"); try deleteResult.get() }
    func download(storage: FileStorage, dir: FileDirectory, name: String) async throws -> URL { record("download:\(name)"); return try downloadResult.get() }
}

@MainActor final class FakeExtrasGateway: ExtrasGateway {
    let api = FakeExtrasAPI()
    var canControl = true
    private(set) var loginRequests = 0
    func requestLogin() { loginRequests += 1 }
    func call<T>(_ work: (any ExtrasAPI) async throws -> T) async throws -> T { try await work(api) }
}

@Suite @MainActor struct PrinterOptionsModelTests {
    private func model(_ gateway: FakeExtrasGateway) -> PrinterOptionsModel { PrinterOptionsModel(gateway: gateway, confirmDelay: .zero) }

    @Test func `load keeps only options with a Dutch text`() async {
        let g = FakeExtrasGateway()
        g.api.optionsResult = .success(PrinterOptions(options: [PrinterOption(key: "sound_enable", enabled: true), PrinterOption(key: "future_thing", enabled: nil)],
                                                      calibrations: ["bed_leveling", "mystery"]))
        let m = model(g)
        await m.load()
        #expect(m.phase == .loaded)
        #expect(m.visibleOptions.map(\.key) == ["sound_enable"])
        #expect(m.visibleCalibrations == ["bed_leveling"])
    }

    @Test func `toggle sends the option and updates the stored value`() async {
        let g = FakeExtrasGateway()
        g.api.optionsResult = .success(PrinterOptions(options: [PrinterOption(key: "sound_enable", enabled: nil)], calibrations: []))
        let m = model(g)
        await m.load()
        await m.toggle("sound_enable", to: true)
        #expect(g.api.calls.contains("set:sound_enable:true"))
        #expect(m.options.first?.enabled == true)
    }

    @Test func `toggle without login opens the login and sends nothing`() async {
        let g = FakeExtrasGateway()
        g.canControl = false
        let m = model(g)
        await m.toggle("sound_enable", to: true)
        #expect(g.loginRequests == 1)
        #expect(g.api.calls.isEmpty)
    }

    @Test func `a refused toggle keeps the old value and explains`() async {
        let g = FakeExtrasGateway()
        g.api.optionsResult = .success(PrinterOptions(options: [PrinterOption(key: "sound_enable", enabled: false)], calibrations: []))
        g.api.setOptionResult = .failure(BridgeError.preconditionFailed(code: "state_stale", message: ""))
        let m = model(g)
        await m.load()
        await m.toggle("sound_enable", to: true)
        #expect(m.options.first?.enabled == false)
        #expect(m.message == ExtrasText.reason("state_stale"))
    }

    @Test func `calibration sends the kind and reports acceptance`() async {
        let g = FakeExtrasGateway()
        let m = model(g)
        #expect(await m.calibrate("vibration"))
        #expect(g.api.calls == ["calibrate:vibration"])
        #expect(m.calibrationSent)
    }

    @Test func `busy printer refusal gets a Dutch reason`() async {
        let g = FakeExtrasGateway()
        g.api.calibrationResult = .failure(BridgeError.preconditionFailed(code: "printer_busy", message: ""))
        let m = model(g)
        #expect(await m.calibrate("bed_leveling") == false)
        #expect(m.message == "The printer is busy. Try again when it is idle.")
    }

    @Test func `start needs the plate-is-empty statement`() {
        #expect(!CalibrationAvailability.canConfirm(selected: "vibration", plateClear: false, available: true))
        #expect(!CalibrationAvailability.canConfirm(selected: nil, plateClear: true, available: true))
        #expect(!CalibrationAvailability.canConfirm(selected: "vibration", plateClear: true, available: false))
        #expect(CalibrationAvailability.canConfirm(selected: "vibration", plateClear: true, available: true))
    }

    @Test func `no calibrations from the bridge hides the section`() async {
        let g = FakeExtrasGateway()
        g.api.optionsResult = .success(PrinterOptions(options: [], calibrations: []))
        let m = model(g)
        await m.load()
        #expect(m.visibleCalibrations.isEmpty)
    }

    @Test func `calibration only when idle online and trusted`() {
        #expect(CalibrationAvailability.canStart(jobState: .idle, printerOnline: true, deviceTrusted: true))
        #expect(CalibrationAvailability.canStart(jobState: .finished, printerOnline: true, deviceTrusted: true))
        #expect(!CalibrationAvailability.canStart(jobState: .running, printerOnline: true, deviceTrusted: true))
        #expect(!CalibrationAvailability.canStart(jobState: .paused, printerOnline: true, deviceTrusted: true))
        #expect(!CalibrationAvailability.canStart(jobState: .idle, printerOnline: false, deviceTrusted: true))
        #expect(!CalibrationAvailability.canStart(jobState: .idle, printerOnline: true, deviceTrusted: false))
        #expect(!CalibrationAvailability.canStart(jobState: nil, printerOnline: true, deviceTrusted: true))
        #expect(CalibrationAvailability.reasonUnavailable(jobState: .running, printerOnline: true) != nil)
        #expect(CalibrationAvailability.reasonUnavailable(jobState: .idle, printerOnline: true) == nil)
    }
}

@Suite @MainActor struct TimelapseModelTests {
    private func file(_ name: String, _ kind: FileKind, _ t: TimeInterval?) -> PrinterFile {
        PrinterFile(name: name, size: 10, modified: t.map { Date(timeIntervalSince1970: $0) }, kind: kind, printable: nil, storage: .usb)
    }

    @Test func `videos are filtered and newest first`() {
        let list = [file("a.mp4", .mp4, 100), file("b.3mf", .threeMF, 300), file("c.avi", .avi, 200), file("d.mp4", .mp4, nil)]
        #expect(TimelapseRules.videos(from: list).map(\.name) == ["c.avi", "a.mp4", "d.mp4"])
        #expect(TimelapseRules.isPlayable(list[0]))
        #expect(!TimelapseRules.isPlayable(list[2]))
    }

    @Test func `load lists the timelapse folder`() async {
        let g = FakeExtrasGateway()
        g.api.listing = .success(FileListing(files: [file("a.mp4", .mp4, 1)]))
        let m = TimelapseModel(gateway: g)
        await m.load()
        #expect(m.phase == .loaded && m.videos.count == 1)
        #expect(g.api.calls == ["files:timelapse"])
    }

    @Test func `missing storage shows the empty state`() async {
        let g = FakeExtrasGateway()
        g.api.listing = .failure(BridgeError.preconditionFailed(code: "no_storage", message: ""))
        let m = TimelapseModel(gateway: g)
        await m.load()
        #expect(m.phase == .noStorage)
    }

    @Test func `open downloads and stages the video`() async throws {
        let g = FakeExtrasGateway()
        let url = FileManager.default.temporaryDirectory.appending(path: "t-\(UUID().uuidString).mp4")
        g.api.downloadResult = .success(url)
        let m = TimelapseModel(gateway: g)
        await m.open(file("a.mp4", .mp4, 1))
        #expect(m.staged?.url == url)
        #expect(m.staged?.isPlayable == true)
        #expect(m.downloading == nil)
    }

    @Test func `a failed download alerts and stages nothing`() async {
        let g = FakeExtrasGateway()
        let m = TimelapseModel(gateway: g)
        await m.open(file("a.mp4", .mp4, 1))
        #expect(m.staged == nil)
        #expect(m.alertMessage != nil)
    }

    @Test func `delete needs a login, then confirm removes the row`() async {
        let g = FakeExtrasGateway()
        g.api.listing = .success(FileListing(files: [file("a.mp4", .mp4, 1), file("b.mp4", .mp4, 2)]))
        let m = TimelapseModel(gateway: g)
        await m.load()
        g.canControl = false
        m.requestDelete(m.videos[0])
        #expect(g.loginRequests == 1 && m.deleteTarget == nil)
        g.canControl = true
        m.requestDelete(m.videos[0])
        #expect(m.deleteTarget != nil)
        #expect(!g.api.calls.contains { $0.hasPrefix("delete:") }, "nothing is deleted before the confirmation")
        await m.confirmDelete()
        #expect(g.api.calls.contains("delete:b.mp4"))
        #expect(m.videos.map(\.name) == ["a.mp4"])
    }

    @Test func `staging gives a safe name in a private folder and discards it`() throws {
        let root = FileManager.default.temporaryDirectory.appending(path: "stage-\(UUID().uuidString)")
        defer { try? FileManager.default.removeItem(at: root) }
        let temp = FileManager.default.temporaryDirectory.appending(path: "dl-\(UUID().uuidString)")
        try Data("x".utf8).write(to: temp)
        let staged = try DownloadStaging.adopt(temp, as: "../evil/a.mp4", root: root)
        #expect(staged.lastPathComponent == "_evil_a.mp4" || staged.lastPathComponent == "evil_a.mp4")
        #expect(staged.path.hasPrefix(root.path))
        #expect(FileManager.default.fileExists(atPath: staged.path))
        DownloadStaging.discard(staged)
        #expect(!FileManager.default.fileExists(atPath: staged.path))
        #expect(DownloadStaging.safeName("") == "file")
        #expect(DownloadStaging.safeName("...") == "file")
    }
}

@Suite struct HistoryTests {
    @Test func `entries decode with dates results and filaments`() throws {
        let json = #"""
        {"entries":[{"id":"a1","file":"benchy","plate":2,"started_at":"2026-11-30T10:00:00Z","ended_at":"2026-11-30T11:00:00Z",
        "duration_sec":3600,"result":"failed","filaments":[{"type":"PLA","color":"FF0000FF"}]},{"id":"b","result":"weird"}]}
        """#
        let list = try JSONDecoder().decode(HistoryList.self, from: Data(json.utf8))
        let first = try #require(list.entries.first)
        #expect(first.result == .failed && first.plate == 2 && first.durationSeconds == 3600)
        #expect(first.startedAt != nil && first.endedAt != nil)
        #expect(first.filaments.first?.rgb == RGB(hex: 0xFF0000))
        #expect(list.entries[1].result == .unknown && list.entries[1].file.isEmpty)
    }

    @Test func `reprint matches the file by job name`() {
        let files = [PrinterFile(name: "Benchy.gcode.3mf", size: 1, modified: nil, kind: .threeMF, printable: true, storage: .usb),
                     PrinterFile(name: "other.3mf", size: 1, modified: nil, kind: .threeMF, printable: true, storage: .usb),
                     PrinterFile(name: "benchy.mp4", size: 1, modified: nil, kind: .mp4, printable: nil, storage: .usb)]
        #expect(HistoryRules.matchingFile(for: HistoryEntry(id: "1", file: "benchy"), in: files)?.name == "Benchy.gcode.3mf")
        #expect(HistoryRules.matchingFile(for: HistoryEntry(id: "1", file: "gone"), in: files) == nil)
        #expect(HistoryRules.matchingFile(for: HistoryEntry(id: "1", file: ""), in: files) == nil)
    }

    @Test func `result text and roles`() {
        #expect(HistoryRules.resultTitle(.success) == "Succeeded")
        #expect(HistoryRules.role(.failed) == .error)
        #expect(HistoryRules.role(.stopped) == .warning)
        let e = HistoryEntry(id: "1", file: "x", durationSeconds: 3600, result: .stopped)
        #expect(HistoryRules.spokenSummary(e).contains("Stopped"))
    }

    @Test @MainActor func `model loads newest list and survives failure`() async {
        let g = FakeExtrasGateway()
        g.api.historyResult = .success(HistoryList(entries: [HistoryEntry(id: "1", file: "a")]))
        let m = HistoryModel(gateway: g)
        await m.load()
        #expect(m.phase == .loaded && m.entries.count == 1)
        g.api.historyResult = .failure(BridgeError.notConfigured)
        await m.load()
        #expect(m.phase == .failed(String(localized: "No printer is set up on the bridge yet.")))
        #expect(await m.thumbnail(for: m.entries[0]) == nil)
    }
}

@Suite struct PrinterExtrasClientTests {
    private func setup() -> (StubServer, BridgeClient) {
        let server = StubServer()
        var config = server.config
        config.deviceToken = "dev-token"
        return (server, server.client(config))
    }

    @Test func `option and calibration bodies and device token`() async throws {
        let (server, client) = setup()
        server.reply("/api/v1/options", StubServer.Reply(status: 202, body: #"{"status":"sent"}"#))
        server.reply("/api/v1/calibration", StubServer.Reply(status: 202, body: #"{"status":"sent"}"#))
        try await client.setOption("sound_enable", enabled: false)
        try await client.startCalibration("vibration")
        let opt = try #require(server.requests(to: "/api/v1/options").first)
        #expect(opt.httpMethod == "POST" && opt.value(forHTTPHeaderField: "X-Device-Token") == "dev-token")
        let optBody = try JSONDecoder().decode(JSONValue.self, from: try #require(opt.httpBodyStreamData()))
        #expect(optBody["option"]?.string == "sound_enable" && optBody["enabled"] == .bool(false))
        let cal = try #require(server.requests(to: "/api/v1/calibration").first)
        let calBody = try JSONDecoder().decode(JSONValue.self, from: try #require(cal.httpBodyStreamData()))
        #expect(calBody["kind"]?.string == "vibration" && calBody["confirm"] == .bool(true))
    }

    @Test func `calibration body carries plate_clear and info reports the switch`() throws {
        let body = try JSONDecoder().decode(JSONValue.self, from: JSONEncoder().encode(CalibrationRequest(kind: "vibration", confirm: true, plateClear: true)))
        #expect(body["plate_clear"] == .bool(true))
        let info = try JSONDecoder().decode(BridgeInfo.self, from: Data(#"{"login_methods":[],"device_trusted":true,"calibration":false}"#.utf8))
        #expect(info.calibration == false)
        let old = try JSONDecoder().decode(BridgeInfo.self, from: Data(#"{"login_methods":[],"device_trusted":true}"#.utf8))
        #expect(old.calibration == nil)
    }

    @Test func `options decode with unknown state as nil`() async throws {
        let (server, client) = setup()
        server.reply("/api/v1/options", json: #"{"options":[{"key":"sound_enable","enabled":true},{"key":"auto_recovery","enabled":null}],"calibrations":["bed_leveling"]}"#)
        let o = try await client.options()
        #expect(o.options.map(\.enabled) == [true, nil])
        #expect(o.calibrations == ["bed_leveling"])
    }

    @Test func `history thumbnail rejects non PNG and maps 202`() async throws {
        let (server, client) = setup()
        server.reply("/api/v1/history/a/thumbnail.png", StubServer.Reply(status: 200, body: "nope"))
        await #expect(throws: FilesError.notPNG) { try await client.historyThumbnail(id: "a") }
        server.reply("/api/v1/history/a/thumbnail.png", StubServer.Reply(status: 202, body: #"{"state":"fetching"}"#))
        await #expect(throws: FilesError.notReady) { try await client.historyThumbnail(id: "a") }
    }
}

private extension URLRequest {
    /// URLProtocol delivers bodies as a stream.
    func httpBodyStreamData() -> Data? {
        if let httpBody { return httpBody }
        guard let stream = httpBodyStream else { return nil }
        stream.open()
        defer { stream.close() }
        var data = Data()
        var buffer = [UInt8](repeating: 0, count: 1024)
        while stream.hasBytesAvailable {
            let n = stream.read(&buffer, maxLength: buffer.count)
            if n <= 0 { break }
            data.append(buffer, count: n)
        }
        return data
    }
}

@Suite struct PrinterIllustrationTests {
    private func status(_ json: String) throws -> PrinterStatus {
        PrinterStatus(state: try JSONDecoder().decode(JSONValue.self, from: Data(json.utf8)))
    }

    @Test func `no status draws a cold dark printer`() {
        #expect(IllustrationState(status: nil) == IllustrationState())
    }

    @Test func `heat and light come from the report`() throws {
        // temp = target << 16 | current: nozzle 1 at 220/220, nozzle 0 cold.
        let hot = (220 << 16) | 220
        let json = #"{"print":{"bed_temper":60,"bed_target_temper":60,"lights_report":[{"node":"chamber_light","mode":"on"}],"device":{"extruder":{"state":33042,"info":[{"id":0,"temp":25},{"id":1,"temp":\#(hot)}]}}}}"#
        let state = IllustrationState(status: try status(json))
        #expect(state.hotNozzles == [1])
        #expect(state.bedHot)
        #expect(state.lightOn)
        #expect(state.spoken.contains("nozzle hot") && state.spoken.contains("light on"))
    }

    @Test func `room temperature parts are not hot`() {
        #expect(!IllustrationState.isHot(.init(current: 24, target: nil)))
        #expect(IllustrationState.isHot(.init(current: 24, target: 60)))
        #expect(IllustrationState.isHot(.init(current: 80, target: nil)))
    }
}
