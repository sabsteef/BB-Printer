import Foundation
import Testing
@testable import PrintBridge

nonisolated final class FakeMakerWorldAPI: MakerWorldAPI, @unchecked Sendable {
    private let lock = NSLock()
    var model: Result<MakerWorldModel, any Error> = .failure(BridgeError.notFound)
    var imports: [MakerWorldImport] = []
    var uploads: [UploadJob] = []
    private(set) var started: [Int64] = []
    private(set) var tokens: [String] = []

    func makerWorldModel(url: String) async throws -> MakerWorldModel { try model.get() }
    func startMakerWorldImport(instanceID: Int64) async throws -> MakerWorldImport {
        lock.withLock { started.append(instanceID) }
        return MakerWorldImport(id: "m_1", state: .downloading)
    }
    func makerWorldImport(id: String) async throws -> MakerWorldImport {
        lock.withLock { imports.count > 1 ? imports.removeFirst() : imports[0] }
    }
    func makerWorldSettings() async throws -> MakerWorldSettings { MakerWorldSettings(tokenSet: !tokens.isEmpty) }
    func setMakerWorldToken(_ token: String) async throws -> MakerWorldSettings {
        lock.withLock { tokens.append(token) }
        return MakerWorldSettings(tokenSet: !token.isEmpty)
    }
    func uploadStatus(id: String) async throws -> UploadJob {
        lock.withLock { uploads.count > 1 ? uploads.removeFirst() : uploads[0] }
    }
}

nonisolated extension MakerWorldSettings {
    init(tokenSet: Bool) { self = (try? JSONDecoder().decode(MakerWorldSettings.self, from: Data(#"{"token_set":\#(tokenSet)}"#.utf8)))! }
}

@MainActor final class FakeMWGateway: MakerWorldGateway {
    let api: FakeMakerWorldAPI
    var canControl = true
    private(set) var loginRequests = 0
    init(api: FakeMakerWorldAPI) { self.api = api }
    func requestLogin() { loginRequests += 1 }
    func call<T>(_ work: (any MakerWorldAPI) async throws -> T) async throws -> T { try await work(api) }
}

private func decode<T: Decodable>(_ type: T.Type, _ json: String) throws -> T {
    try JSONDecoder().decode(type, from: Data(json.utf8))
}

private let sampleModel = try! decode(MakerWorldModel.self, """
{"model_id":42,"title":"Benchy","profiles":[{"instance_id":7,"profile_id":99,"title":"0.2"},{"instance_id":8,"profile_id":100,"title":"0.4"}],"selected_profile_id":100}
""")

@Suite @MainActor struct MakerWorldTests {
    private func make(_ api: FakeMakerWorldAPI, canControl: Bool = true) -> (MakerWorldImportModel, FakeMWGateway) {
        let gateway = FakeMWGateway(api: api)
        gateway.canControl = canControl
        let model = MakerWorldImportModel(gateway: gateway, pollInterval: .milliseconds(1))
        model.urlText = "https://makerworld.com/en/models/42-benchy#profileId-100"
        return (model, gateway)
    }

    @Test func linkValidation() {
        #expect(MakerWorldImportModel.looksLikeModelLink("https://makerworld.com/en/models/1-x"))
        #expect(!MakerWorldImportModel.looksLikeModelLink("http://makerworld.com/en/models/1"))
        #expect(!MakerWorldImportModel.looksLikeModelLink("https://makerworld.com.evil.io/models/1"))
        #expect(!MakerWorldImportModel.looksLikeModelLink("hello"))
    }

    @Test func resolveSelectsLinkedProfile() async {
        let api = FakeMakerWorldAPI()
        api.model = .success(sampleModel)
        let (model, _) = make(api)
        await model.resolve()
        #expect(model.phase == .resolved(sampleModel))
        #expect(model.selectedInstance == 8)
    }

    /// Without SD or USB the bridge puts the import on internal storage; the print sheet must look for it there.
    @Test func importOnInternalStorageFinishesAsAnEMMCFile() async throws {
        let job = try decode(MakerWorldImport.self, #"{"import_id":"m_1","state":"uploading","upload_id":"u_1","storage":"emmc","name":"a.3mf","error":null}"#)
        #expect(job.storage == .emmc)
        let api = FakeMakerWorldAPI()
        api.model = .success(sampleModel)
        api.imports = [job]
        api.uploads = [try decode(UploadJob.self, #"{"upload_id":"u_1","name":"a.3mf","state":"done","bytes_sent":5,"bytes_total":5,"error":null}"#)]
        let (model, _) = make(api)
        await model.resolve()
        await model.startImport()
        guard case .finished(let file) = model.phase else { Issue.record("phase \(model.phase)"); return }
        #expect(file.storage == .emmc)
    }

    /// The upload status is the final word on where the file went, also when the import job did not say.
    @Test func uploadStatusStorageWins() async throws {
        let api = FakeMakerWorldAPI()
        api.model = .success(sampleModel)
        api.imports = [MakerWorldImport(id: "m_1", state: .uploading, uploadID: "u_1", name: "a.3mf")]
        api.uploads = [try decode(UploadJob.self, #"{"upload_id":"u_1","name":"a.3mf","state":"done","bytes_sent":5,"bytes_total":5,"error":null,"storage":"emmc"}"#)]
        let (model, _) = make(api)
        await model.resolve()
        await model.startImport()
        guard case .finished(let file) = model.phase else { Issue.record("phase \(model.phase)"); return }
        #expect(file.storage == .emmc)
    }

    @Test func resolveFailureIsDutch() async {
        let (model, _) = make(FakeMakerWorldAPI())
        await model.resolve()
        #expect(model.phase == .failed("This model or profile was not found on MakerWorld."))
    }

    @Test func importRunsToFinished() async throws {
        let api = FakeMakerWorldAPI()
        api.model = .success(sampleModel)
        api.imports = [MakerWorldImport(id: "m_1", state: .validating), MakerWorldImport(id: "m_1", state: .uploading, uploadID: "u_1", name: "a.3mf")]
        api.uploads = [try decode(UploadJob.self, #"{"upload_id":"u_1","name":"a.3mf","state":"done","bytes_sent":5,"bytes_total":5,"error":null}"#)]
        let (model, _) = make(api)
        await model.resolve()
        await model.startImport()
        guard case .finished(let file) = model.phase else { Issue.record("phase \(model.phase)"); return }
        #expect(file.name == "a.3mf")
        #expect(api.started == [8])
    }

    @Test func failedImportShowsMappedMessage() async throws {
        let api = FakeMakerWorldAPI()
        api.model = .success(sampleModel)
        api.imports = [MakerWorldImport(id: "m_1", state: .failed, error: "x", errorCode: "not_printable")]
        let (model, _) = make(api)
        await model.resolve()
        await model.startImport()
        guard case .failed(let text) = model.phase else { Issue.record("phase \(model.phase)"); return }
        #expect(text.contains("sliced"))
    }

    @Test func untrustedDeviceAsksForLogin() async {
        let api = FakeMakerWorldAPI()
        api.model = .success(sampleModel)
        let (model, gateway) = make(api, canControl: false)
        await model.resolve()
        await model.startImport()
        #expect(gateway.loginRequests == 1)
        #expect(api.started.isEmpty)
    }

    @Test func missingTokenMessage() {
        let text = MakerWorldImportModel.message(for: BridgeError.preconditionFailed(code: "token_missing", message: ""))
        #expect(text.contains("Settings"))
    }
}
