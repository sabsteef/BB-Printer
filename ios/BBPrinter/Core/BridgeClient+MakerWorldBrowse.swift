import Foundation

/// What the Models tab needs from the bridge. `BridgeClient` is the real one; tests use a fake.
nonisolated protocol MakerWorldBrowseAPI: MakerWorldAPI {
    func modelsFeed(kind: ModelFeedKind, offset: Int, limit: Int) async throws -> ModelPage
    func modelsSearch(query: String, sort: ModelSort, offset: Int, limit: Int) async throws -> ModelPage
    func modelDetail(id: Int64) async throws -> ModelDetail
    func modelFavorites(offset: Int, limit: Int) async throws -> ModelPage
    func setModelFavorite(id: Int64, on: Bool) async throws
    func modelNavs() async throws -> [ModelNav]
    func modelImage(url: URL, width: Int) async throws -> Data
    func makerWorldLogin(account: String, password: String, code: String?) async throws -> MakerWorldLoginResult
    func makerWorldLogout() async throws -> MakerWorldSettings
}

/// Browse endpoints of /api/v1/makerworld. All need the device login, also the GETs.
nonisolated extension BridgeClient: MakerWorldBrowseAPI {
    private func browse<T: Decodable & Sendable>(_ type: T.Type, _ path: String, _ query: [URLQueryItem]) async throws -> T {
        try await decode(type, from: makeRequest(path, query: query, sendDeviceToken: true))
    }

    func modelsFeed(kind: ModelFeedKind, offset: Int, limit: Int) async throws -> ModelPage {
        try await browse(ModelPage.self, "api/v1/makerworld/feed", [
            URLQueryItem(name: "kind", value: kind.rawValue),
            URLQueryItem(name: "offset", value: String(offset)),
            URLQueryItem(name: "limit", value: String(limit)),
        ])
    }

    func modelNavs() async throws -> [ModelNav] {
        try await browse([ModelNav].self, "api/v1/makerworld/navs", [])
    }

    func modelsSearch(query: String, sort: ModelSort, offset: Int, limit: Int) async throws -> ModelPage {
        var items = [URLQueryItem(name: "q", value: query), URLQueryItem(name: "offset", value: String(offset)),
                     URLQueryItem(name: "limit", value: String(limit))]
        if sort != .relevance { items.append(URLQueryItem(name: "sort", value: sort.rawValue)) }
        return try await browse(ModelPage.self, "api/v1/makerworld/search", items)
    }

    func modelDetail(id: Int64) async throws -> ModelDetail {
        try await browse(ModelDetail.self, "api/v1/makerworld/models/\(id)", [])
    }

    func modelFavorites(offset: Int, limit: Int) async throws -> ModelPage {
        try await browse(ModelPage.self, "api/v1/makerworld/favorites", [
            URLQueryItem(name: "offset", value: String(offset)),
            URLQueryItem(name: "limit", value: String(limit)),
        ])
    }

    func setModelFavorite(id: Int64, on: Bool) async throws {
        _ = try await data(for: makeRequest("api/v1/makerworld/favorites/\(id)", method: on ? "POST" : "DELETE"))
    }

    /// A picture through the bridge's image proxy; the app never contacts the picture host itself.
    /// `width` is a pixel width the bridge snaps to the sizes the picture host offers.
    func modelImage(url: URL, width: Int) async throws -> Data {
        try await data(for: makeRequest("api/v1/makerworld/images",
                                        query: [URLQueryItem(name: "url", value: url.absoluteString), URLQueryItem(name: "w", value: String(width))],
                                        sendDeviceToken: true))
    }

    /// The password goes to the bridge once and is never stored by the app.
    func makerWorldLogin(account: String, password: String, code: String?) async throws -> MakerWorldLoginResult {
        struct Body: Encodable { let account: String; let password: String; let code: String? }
        let body = try await send(json: Body(account: account, password: password, code: code), to: "api/v1/makerworld/login")
        do { return try JSONDecoder().decode(MakerWorldLoginResult.self, from: body) } catch { throw BridgeError.invalidResponse }
    }

    func makerWorldLogout() async throws -> MakerWorldSettings {
        let body = try await data(for: makeRequest("api/v1/makerworld/login", method: "DELETE"))
        do { return try JSONDecoder().decode(MakerWorldSettings.self, from: body) } catch { throw BridgeError.invalidResponse }
    }
}
