import Foundation

nonisolated struct MakerWorldProfile: Decodable, Sendable, Equatable, Identifiable {
    let instanceID: Int64
    let profileID: Int64
    let title: String
    let coverURL: URL?

    var id: Int64 { instanceID }

    enum CodingKeys: String, CodingKey {
        case title
        case instanceID = "instance_id"
        case profileID = "profile_id"
        case coverURL = "cover_url"
    }
}

nonisolated struct MakerWorldModel: Decodable, Sendable, Equatable {
    let modelID: Int64
    let title: String
    let coverURL: URL?
    let profiles: [MakerWorldProfile]
    let selectedProfileID: Int64?

    enum CodingKeys: String, CodingKey {
        case title, profiles
        case modelID = "model_id"
        case coverURL = "cover_url"
        case selectedProfileID = "selected_profile_id"
    }
}

/// One import on the bridge. `uploadID` appears once the file was handed to the printer upload.
nonisolated struct MakerWorldImport: Decodable, Sendable, Equatable {
    enum State: String, Sendable { case downloading, validating, uploading, failed, unknown }

    let id: String
    let state: State
    let bytesDone: Int64
    let uploadID: String?
    /// Where the bridge puts the file: USB/SD, or internal storage when the printer has neither.
    let storage: FileStorage?
    let name: String?
    let error: String?
    let errorCode: String?

    enum CodingKeys: String, CodingKey {
        case id = "import_id"
        case state, name, error
        case bytesDone = "bytes_done"
        case uploadID = "upload_id"
        case storage
        case errorCode = "error_code"
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        state = State(rawValue: try c.decode(String.self, forKey: .state)) ?? .unknown
        bytesDone = try c.decodeIfPresent(Int64.self, forKey: .bytesDone) ?? 0
        uploadID = try c.decodeIfPresent(String.self, forKey: .uploadID)
        storage = try c.decodeIfPresent(String.self, forKey: .storage).flatMap(FileStorage.init(rawValue:))
        name = try c.decodeIfPresent(String.self, forKey: .name)
        error = try c.decodeIfPresent(String.self, forKey: .error)
        errorCode = try c.decodeIfPresent(String.self, forKey: .errorCode)
    }

    init(id: String, state: State, bytesDone: Int64 = 0, uploadID: String? = nil, storage: FileStorage? = nil, name: String? = nil,
         error: String? = nil, errorCode: String? = nil) {
        self.id = id
        self.state = state
        self.bytesDone = bytesDone
        self.uploadID = uploadID
        self.storage = storage
        self.name = name
        self.error = error
        self.errorCode = errorCode
    }
}

nonisolated struct MakerWorldSettings: Decodable, Sendable, Equatable {
    let tokenSet: Bool
    enum CodingKeys: String, CodingKey { case tokenSet = "token_set" }
}

/// What the MakerWorld feature needs from the bridge. `BridgeClient` is the real one; tests use a fake.
nonisolated protocol MakerWorldAPI: Sendable {
    func makerWorldModel(url: String) async throws -> MakerWorldModel
    func startMakerWorldImport(instanceID: Int64) async throws -> MakerWorldImport
    func makerWorldImport(id: String) async throws -> MakerWorldImport
    func makerWorldSettings() async throws -> MakerWorldSettings
    func setMakerWorldToken(_ token: String) async throws -> MakerWorldSettings
    func uploadStatus(id: String) async throws -> UploadJob
}

/// Endpoints for importing MakerWorld models (/api/v1/makerworld) and its token setting.
nonisolated extension BridgeClient: MakerWorldAPI {
    func makerWorldModel(url: String) async throws -> MakerWorldModel {
        try await decode(MakerWorldModel.self, from: makeRequest("api/v1/makerworld/models", query: [URLQueryItem(name: "url", value: url)], sendDeviceToken: true))
    }

    func startMakerWorldImport(instanceID: Int64) async throws -> MakerWorldImport {
        struct Body: Encodable { let instance_id: Int64 }
        let body = try await send(json: Body(instance_id: instanceID), to: "api/v1/makerworld/imports")
        do { return try JSONDecoder().decode(MakerWorldImport.self, from: body) } catch { throw BridgeError.invalidResponse }
    }

    func makerWorldImport(id: String) async throws -> MakerWorldImport {
        var request = makeRequest("api/v1/makerworld/imports", sendDeviceToken: true)
        request.url = Self.fileURL(base: url("api/v1/makerworld/imports"), components: [id])
        return try await decode(MakerWorldImport.self, from: request)
    }

    func makerWorldSettings() async throws -> MakerWorldSettings {
        try await decode(MakerWorldSettings.self, from: makeRequest("api/v1/settings/makerworld"))
    }

    /// An empty token removes the stored one. The bridge never returns the token.
    func setMakerWorldToken(_ token: String) async throws -> MakerWorldSettings {
        struct Body: Encodable { let token: String }
        let body = try await send(json: Body(token: token), to: "api/v1/settings/makerworld", method: "PUT")
        do { return try JSONDecoder().decode(MakerWorldSettings.self, from: body) } catch { throw BridgeError.invalidResponse }
    }
}
