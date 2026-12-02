import Foundation
import Testing
@testable import PrintBridge

@Suite struct FilesClientTests {
    private func setup(deviceToken: String? = "dev-token") -> (StubServer, BridgeClient) {
        let server = StubServer()
        var config = server.config
        config.deviceToken = deviceToken
        return (server, server.client(config))
    }

    @Test func `file urls encode each name as one path segment`() throws {
        let (_, client) = setup()
        let request = client.fileRequest(storage: .usb, dir: .root, name: "a b#1?%/x (2).3mf", suffix: ["meta"])
        let url = try #require(request.url)
        #expect(url.query == nil && url.fragment == nil)
        #expect(url.absoluteString.hasSuffix("/api/v1/files/usb/root/a%20b%231%3F%25%2Fx%20(2).3mf/meta"))
    }

    @Test func `list sends storage and dir and decodes`() async throws {
        let (server, client) = setup()
        server.reply("/api/v1/files", json: #"{"storage":"usb","dir":"timelapse","files":[{"name":"a.mp4","size":1,"kind":"mp4"}],"free_bytes":null}"#)
        let listing = try await client.files(storage: .usb, dir: .timelapse)
        #expect(listing.files.first?.kind == .mp4)
        let query = try #require(server.requests(to: "/api/v1/files").first?.url?.query)
        #expect(query.contains("storage=usb") && query.contains("dir=timelapse"))
    }

    @Test func `meta distinguishes 200 from 202 fetching`() async throws {
        let (server, client) = setup()
        server.reply("/api/v1/files/usb/root/a.3mf/meta", Reply202.fetching)
        #expect(try await client.meta(storage: .usb, dir: .root, name: "a.3mf") == .fetching)
        server.reply("/api/v1/files/usb/root/a.3mf/meta", json: #"{"name":"a.3mf","plates":[]}"#)
        #expect(try await client.meta(storage: .usb, dir: .root, name: "a.3mf") == .ready(FileMeta(name: "a.3mf")))
        server.reply("/api/v1/files/usb/root/a.3mf/meta", json: "not json")
        await #expect(throws: BridgeError.invalidResponse) { try await client.meta(storage: .usb, dir: .root, name: "a.3mf") }
    }

    @Test func `delete carries the device token and maps file_in_use`() async throws {
        let (server, client) = setup()
        server.reply("/api/v1/files/usb/root/a.3mf", StubServer.Reply(status: 204))
        try await client.delete(storage: .usb, dir: .root, name: "a.3mf")
        let request = try #require(server.requests(to: "/api/v1/files/usb/root/a.3mf").first)
        #expect(request.httpMethod == "DELETE" && request.value(forHTTPHeaderField: "X-Device-Token") == "dev-token")

        server.reply("/api/v1/files/usb/root/a.3mf", json: #"{"error":"busy printing","code":"precondition_failed","reason":"file_in_use"}"#, status: 412)
        await #expect(throws: BridgeError.preconditionFailed(code: "file_in_use", message: "busy printing")) {
            try await client.delete(storage: .usb, dir: .root, name: "a.3mf")
        }
    }

    @Test func `a missing device token on delete surfaces as login required`() async {
        let (server, client) = setup(deviceToken: nil)
        server.reply("/api/v1/files/usb/root/a.3mf", json: #"{"error":"login","code":"login_required"}"#, status: 403)
        await #expect(throws: BridgeError.loginRequired) { try await client.delete(storage: .usb, dir: .root, name: "a.3mf") }
    }

    @Test func `upload puts the file as a stream, with overwrite only when asked`() async throws {
        let (server, client) = setup()
        server.reply("/api/v1/files/usb/a.3mf", StubServer.Reply(status: 202, body: #"{"upload_id":"u_1","name":"a.3mf","state":"transferring"}"#))
        let file = FileManager.default.temporaryDirectory.appending(component: "client-\(UUID().uuidString).3mf")
        try Data(repeating: 1, count: 64).write(to: file)
        defer { try? FileManager.default.removeItem(at: file) }

        let accepted = try await client.upload(fileURL: file, name: "a.3mf", storage: .usb, overwrite: false, progress: { _ in })
        #expect(accepted.id == "u_1")
        _ = try await client.upload(fileURL: file, name: "a.3mf", storage: .usb, overwrite: true, progress: { _ in })
        let requests = server.requests(to: "/api/v1/files/usb/a.3mf")
        #expect(requests.count == 2)
        #expect(requests[0].httpMethod == "PUT" && requests[0].url?.query == nil)
        #expect(requests[1].url?.query == "overwrite=true")
        #expect(requests[0].value(forHTTPHeaderField: "Content-Type") == "application/octet-stream")
        #expect(requests[0].value(forHTTPHeaderField: "X-Device-Token") == "dev-token")
    }

    @Test func `upload errors map: 409 conflict, 413 too large`() async throws {
        let (server, client) = setup()
        let file = FileManager.default.temporaryDirectory.appending(component: "client-\(UUID().uuidString).3mf")
        try Data(repeating: 1, count: 8).write(to: file)
        defer { try? FileManager.default.removeItem(at: file) }
        server.reply("/api/v1/files/usb/a.3mf", json: #"{"error":"x","code":"conflict"}"#, status: 409)
        await #expect(throws: BridgeError.conflict) { try await client.upload(fileURL: file, name: "a.3mf", storage: .usb, overwrite: false, progress: { _ in }) }
        server.reply("/api/v1/files/usb/a.3mf", json: #"{"error":"x","code":"too_large"}"#, status: 413)
        await #expect(throws: BridgeError.tooLarge) { try await client.upload(fileURL: file, name: "a.3mf", storage: .usb, overwrite: false, progress: { _ in }) }
    }

    @Test func `upload status and thumbnail use their routes`() async throws {
        let (server, client) = setup()
        server.reply("/api/v1/files/uploads/u_1", json: #"{"upload_id":"u_1","name":"a.3mf","state":"validating","bytes_sent":0,"bytes_total":10,"error":null}"#)
        #expect(try await client.uploadStatus(id: "u_1").state == .validating)
        server.reply("/api/v1/files/usb/root/a.3mf/plates/2/thumbnail.png", json: "PNG")
        await #expect(throws: FilesError.notPNG) { try await client.thumbnail(storage: .usb, dir: .root, name: "a.3mf", plate: 2) }
        server.reply("/api/v1/files/usb/root/a.3mf/plates/2/thumbnail.png", Reply202.fetching)
        await #expect(throws: FilesError.notReady) { try await client.thumbnail(storage: .usb, dir: .root, name: "a.3mf", plate: 2) }
    }

    @Test func `staging copies the file and removes it again`() async throws {
        let source = FileManager.default.temporaryDirectory.appending(component: "src-\(UUID().uuidString).3mf")
        try Data(repeating: 3, count: 32).write(to: source)
        defer { try? FileManager.default.removeItem(at: source) }
        let staged = try await UploadStaging.stage(source)
        #expect(staged.size == 32 && staged.name == source.lastPathComponent && FileManager.default.fileExists(atPath: staged.url.path))
        UploadStaging.discard(staged)
        #expect(!FileManager.default.fileExists(atPath: staged.directory.path))
        await #expect(throws: UploadStagingError.unreadable) {
            try await UploadStaging.stage(FileManager.default.temporaryDirectory.appending(component: "missing-\(UUID().uuidString).3mf"))
        }
    }
}

private enum Reply202 {
    static let fetching = StubServer.Reply(status: 202, body: #"{"state":"fetching"}"#)
}
