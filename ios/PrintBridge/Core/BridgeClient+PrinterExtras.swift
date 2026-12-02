import Foundation

/// What the printer-extras features (settings, timelapse, history) need from the bridge. Tests use a fake.
nonisolated protocol ExtrasAPI: Sendable {
    func options() async throws -> PrinterOptions
    func setOption(_ key: String, enabled: Bool) async throws
    func startCalibration(_ kind: String) async throws
    func amsSettings() async throws -> AMSSettings
    func setAMSSettings(_ settings: AMSSettingsRequest) async throws
    func cameraSettings() async throws -> CameraSettings
    func changeCamera(_ change: CameraChange) async throws
    func safetySettings() async throws -> SafetySettings
    func setDoorMode(_ mode: DoorMode) async throws
    func jobObjects() async throws -> JobObjects
    func skipObjects(ids: [Int]) async throws
    func history() async throws -> HistoryList
    func historyThumbnail(id: String) async throws -> Data
    func files(storage: FileStorage, dir: FileDirectory) async throws -> FileListing
    func delete(storage: FileStorage, dir: FileDirectory, name: String) async throws
    /// Downloads one file into a fresh temporary folder and returns its URL. The caller removes it.
    func download(storage: FileStorage, dir: FileDirectory, name: String) async throws -> URL
}

nonisolated extension BridgeClient: ExtrasAPI {
    func options() async throws -> PrinterOptions {
        try await decode(PrinterOptions.self, from: makeRequest("api/v1/options"))
    }

    /// Needs the device token.
    func setOption(_ key: String, enabled: Bool) async throws {
        try await send(json: OptionRequest(option: key, enabled: enabled), to: "api/v1/options")
    }

    /// Needs the device token. Always sent with `confirm` and `plate_clear`: the sheet asks for both first.
    func startCalibration(_ kind: String) async throws {
        try await send(json: CalibrationRequest(kind: kind, confirm: true, plateClear: true), to: "api/v1/calibration")
    }

    func amsSettings() async throws -> AMSSettings {
        try await decode(AMSSettings.self, from: makeRequest("api/v1/ams/settings"))
    }

    /// Needs the device token.
    func setAMSSettings(_ settings: AMSSettingsRequest) async throws {
        try await send(json: settings, to: "api/v1/ams/settings")
    }

    func cameraSettings() async throws -> CameraSettings {
        try await decode(CameraSettings.self, from: makeRequest("api/v1/camera/settings"))
    }

    /// Needs the device token.
    func changeCamera(_ change: CameraChange) async throws {
        try await send(json: CameraChangeRequest(change), to: "api/v1/camera/settings")
    }

    func safetySettings() async throws -> SafetySettings {
        try await decode(SafetySettings.self, from: makeRequest("api/v1/safety"))
    }

    /// Needs the device token.
    func setDoorMode(_ mode: DoorMode) async throws {
        try await send(json: DoorModeRequest(doorMode: mode.rawValue), to: "api/v1/safety")
    }

    func history() async throws -> HistoryList {
        try await decode(HistoryList.self, from: makeRequest("api/v1/history"))
    }

    func historyThumbnail(id: String) async throws -> Data {
        var request = makeRequest("api/v1/history")
        request.url = Self.fileURL(base: url("api/v1/history"), components: [id, "thumbnail.png"])
        let (body, response) = try await session.data(for: request)
        try Self.check(response, body: body)
        if (response as? HTTPURLResponse)?.statusCode == 202 { throw FilesError.notReady }
        guard body.starts(with: FilesError.pngSignature) else { throw FilesError.notPNG }
        return body
    }

    func download(storage: FileStorage, dir: FileDirectory, name: String) async throws -> URL {
        var request = fileRequest(storage: storage, dir: dir, name: name)
        request.timeoutInterval = 120
        let (temp, response) = try await session.download(for: request)
        defer { try? FileManager.default.removeItem(at: temp) }
        try Self.check(response, body: Data())
        return try DownloadStaging.adopt(temp, as: name)
    }
}

/// Moves a downloaded file into its own folder under the app's temp directory, named like the printer file, so a
/// share sheet and a player see a sensible name and extension.
nonisolated enum DownloadStaging {
    static let folder = "PrintBridgeDownloads"

    /// A file name that is one safe path segment: no separators, no leading dot, never empty.
    static func safeName(_ name: String) -> String {
        let cleaned = name.map { "/\\:\0".contains($0) ? "_" : $0 }.reduce(into: "") { $0.append($1) }
        let trimmed = cleaned.drop { $0 == "." || $0 == " " }
        return trimmed.isEmpty ? String(localized: "file") : String(trimmed.prefix(128))
    }

    static func adopt(_ temp: URL, as name: String, root: URL = FileManager.default.temporaryDirectory) throws -> URL {
        let dir = root.appending(path: folder).appending(path: UUID().uuidString)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        let target = dir.appending(path: safeName(name))
        try FileManager.default.moveItem(at: temp, to: target)
        return target
    }

    /// Removes a staged file and its private folder. A file that is not inside the staging folder is removed alone,
    /// never its parent directory.
    static func discard(_ file: URL) {
        let dir = file.deletingLastPathComponent()
        let inStaging = dir.deletingLastPathComponent().lastPathComponent == folder
        try? FileManager.default.removeItem(at: inStaging ? dir : file)
    }

    /// Clears leftovers of earlier runs, e.g. after the app was killed during playback.
    static func sweepAll(root: URL = FileManager.default.temporaryDirectory) {
        try? FileManager.default.removeItem(at: root.appending(path: folder))
    }
}
