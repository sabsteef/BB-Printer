import Foundation
import Testing
@testable import PrintBridge

nonisolated final class FakeBrowseAPI: MakerWorldBrowseAPI, @unchecked Sendable {
    private let lock = NSLock()
    var feed: [ModelFeedKind: Result<ModelPage, any Error>] = [:]
    var navs: Result<[ModelNav], any Error> = .success([])
    var searchResult: Result<ModelPage, any Error> = .success(ModelPage(items: []))
    var detail: Result<ModelDetail, any Error> = .failure(BridgeError.notFound)
    var favorites: Result<ModelPage, any Error> = .success(ModelPage(items: []))
    var favoriteFailure: (any Error)?
    var loginResults: [Result<MakerWorldLoginResult, any Error>] = []
    private(set) var searches: [String] = []
    private(set) var favoriteCalls: [Bool] = []
    private(set) var logins: [(String, String, String?)] = []
    private(set) var tokens: [String] = []

    func modelsFeed(kind: ModelFeedKind, offset: Int, limit: Int) async throws -> ModelPage { try (feed[kind] ?? .success(ModelPage(items: []))).get() }
    func modelsSearch(query: String, sort: ModelSort, offset: Int, limit: Int) async throws -> ModelPage {
        lock.withLock { searches.append("\(query)|\(sort.rawValue)|\(offset)") }
        return try searchResult.get()
    }
    func modelDetail(id: Int64) async throws -> ModelDetail { try detail.get() }
    func modelFavorites(offset: Int, limit: Int) async throws -> ModelPage { try favorites.get() }
    func setModelFavorite(id: Int64, on: Bool) async throws {
        lock.withLock { favoriteCalls.append(on) }
        if let favoriteFailure { throw favoriteFailure }
    }
    func modelNavs() async throws -> [ModelNav] { try navs.get() }
    func modelImage(url: URL, width: Int) async throws -> Data { Data() }
    func makerWorldLogin(account: String, password: String, code: String?) async throws -> MakerWorldLoginResult {
        lock.withLock { logins.append((account, password, code)) }
        return try lock.withLock { loginResults.isEmpty ? .success(MakerWorldLoginResult(status: .ok, tokenSet: true)) : loginResults.removeFirst() }.get()
    }
    func makerWorldLogout() async throws -> MakerWorldSettings { MakerWorldSettings(tokenSet: false) }
    func makerWorldModel(url: String) async throws -> MakerWorldModel { throw BridgeError.notFound }
    func startMakerWorldImport(instanceID: Int64) async throws -> MakerWorldImport { throw BridgeError.notFound }
    func makerWorldImport(id: String) async throws -> MakerWorldImport { throw BridgeError.notFound }
    func makerWorldSettings() async throws -> MakerWorldSettings { MakerWorldSettings(tokenSet: false) }
    func setMakerWorldToken(_ token: String) async throws -> MakerWorldSettings {
        lock.withLock { tokens.append(token) }
        return MakerWorldSettings(tokenSet: !token.isEmpty)
    }
    func uploadStatus(id: String) async throws -> UploadJob { throw BridgeError.notFound }
}

@MainActor final class FakeModelsGateway: ModelsGateway {
    let api: FakeBrowseAPI
    var canControl = true
    private(set) var loginRequests = 0
    init(api: FakeBrowseAPI = FakeBrowseAPI()) { self.api = api }
    func requestLogin() { loginRequests += 1 }
    func call<T>(_ work: (any MakerWorldBrowseAPI) async throws -> T) async throws -> T { try await work(api) }
}

private func decode<T: Decodable>(_ type: T.Type, _ json: String) throws -> T {
    try JSONDecoder().decode(type, from: Data(json.utf8))
}

private func cards(_ ids: Range<Int>) -> [ModelCard] { ids.map { ModelCard(id: Int64($0), title: "Model \($0)") } }

@Suite struct ModelsDecodingTests {
    @Test func `page decodes with missing optional fields`() throws {
        let page = try decode(ModelPage.self, #"{"items":[{"id":1,"title":"A","cover_url":"https://public-cdn.bblmw.com/a.png","author":"Ann","likes":12,"downloads":340,"prints":5},{"id":2}],"total":45,"offset":0,"next_offset":2}"#)
        #expect(page.items.count == 2 && page.nextOffset == 2 && page.total == 45)
        #expect(page.items[0].coverURL?.host() == "public-cdn.bblmw.com" && page.items[0].likes == 12)
        #expect(page.items[1].title == "" && page.items[1].likes == 0)
    }

    @Test func `detail decodes profiles and compatibility`() throws {
        let d = try decode(ModelDetail.self, #"""
        {"id":42,"title":"Box","author":{"name":"Ann"},"images":["https://public-cdn.bblmw.com/1.png"],"description":"Hi","likes":3,"downloads":4,"prints":5,"favorited":true,"h2d_compatible":true,
         "profiles":[{"instance_id":7,"profile_id":70,"title":"0.4","plates":2,"print_seconds":7500,"weight_grams":31.5,"needs_ams":true,
           "filaments":[{"type":"PLA","color":"FF0000","name":"Red","grams":12.5}],"compatibility":[{"printer":"Bambu Lab H2D","nozzle_diameter":0.4}],
           "h2d_compatible":true,"nozzle_mismatch":false}]}
        """#)
        #expect(d.favorited && d.h2dCompatible && d.images.count == 1)
        let p = try #require(d.profiles.first)
        #expect(p.instanceID == 7 && p.plates == 2 && p.needsAMS && p.h2dCompatible && p.compatibility.first?.nozzleDiameter == 0.4)
        #expect(p.filaments.first?.type == "PLA")
    }

    @Test func `login status survives unknown values`() throws {
        #expect(try decode(MakerWorldLoginResult.self, #"{"status":"code_required","token_set":false}"#).status == .codeRequired)
        #expect(try decode(MakerWorldLoginResult.self, #"{"status":"something_new"}"#).status == .unknown)
    }

    @Test func `text helpers`() {
        #expect(7_500.printDurationText == "2 hr, 5 min")
        #expect(2_700.printDurationText == "45 min")
        #expect(0.printDurationText == "unknown")
        #expect(ModelProfileRow.color("zz") == .gray)
        let facts = ModelProfileRow.facts(ModelProfile(instanceID: 1, title: "x", plates: 1, printSeconds: 3600, weightGrams: 20, needsAMS: true,
                                                       status: .otherPrinter, printerName: "A1", nozzleDiameter: 0.4))
        #expect(facts == "1 plate · 1 hr · 20 g · Needs AMS · Sliced for A1 · 0.4")
    }

    @Test func `client sends the device token on browse reads`() async throws {
        let server = StubServer()
        var config = server.config
        config.deviceToken = "dev-token"
        let client = server.client(config)
        server.reply("/api/v1/makerworld/feed", json: #"{"items":[],"total":0,"offset":0,"next_offset":0}"#)
        server.reply("/api/v1/makerworld/images", Reply.png)
        _ = try await client.modelsFeed(kind: .trending, offset: 0, limit: 12)
        let request = try #require(server.requests(to: "/api/v1/makerworld/feed").first)
        #expect(request.value(forHTTPHeaderField: "X-Device-Token") == "dev-token")
        #expect(request.url?.query?.contains("kind=trending") == true)
        let image = try await client.modelImage(url: URL(string: "https://public-cdn.bblmw.com/a.png?x=1&y=2")!, width: 400)
        #expect(image.count == 3)
        let imageRequest = try #require(server.requests(to: "/api/v1/makerworld/images").first)
        #expect(imageRequest.value(forHTTPHeaderField: "X-Device-Token") == "dev-token")
        let sent = URLComponents(url: try #require(imageRequest.url), resolvingAgainstBaseURL: false)?.queryItems?.first { $0.name == "url" }?.value
        #expect(sent == "https://public-cdn.bblmw.com/a.png?x=1&y=2")
        #expect(imageRequest.url?.query?.contains("w=400") == true)
    }
}

private enum Reply {
    static let png = StubServer.Reply(status: 200, headers: ["Content-Type": "image/png"], body: "PNG")
}

@Suite @MainActor struct ModelsLogicTests {
    @Test func `card list appends pages without repeats and stops at the end`() {
        var list = CardList()
        list.append(ModelPage(items: cards(0..<3), nextOffset: 3))
        list.append(ModelPage(items: cards(2..<5), nextOffset: 0))
        #expect(list.items.map(\.id) == [0, 1, 2, 3, 4])
        #expect(list.nextOffset == nil)
    }

    @Test func `home loads both sections and keeps one failure apart`() async {
        let api = FakeBrowseAPI()
        api.feed[.recommended] = .success(ModelPage(items: cards(0..<2), nextOffset: 2))
        api.feed[.trending] = .failure(BridgeError.preconditionFailed(code: "token_missing", message: ""))
        let home = ModelsHomeModel(gateway: FakeModelsGateway(api: api))
        await home.load()
        #expect(home.recommended.list.items.count == 2 && home.recommended.list.phase == .loaded)
        #expect(home.trending.list.phase == .failed("Sign in to MakerWorld to browse models.", needsAccount: true))
        #expect(home.needsAccount)
    }

    @Test func `category tabs come from the navs and exclude the fixed ones`() async throws {
        let api = FakeBrowseAPI()
        let navs = try JSONDecoder().decode([ModelNav].self, from: Data(
            #"[{"key":"Foryou","name":"For you"},{"key":"Trending","name":"Trending"},{"key":"category_400","name":"Household"}]"#.utf8))
        api.navs = .success(navs)
        let home = ModelsHomeModel(gateway: FakeModelsGateway(api: api))
        await home.load()
        #expect(home.categories.map(\.key) == ["category_400"])
        #expect(ModelsTab.all(categories: home.categories).map(\.id) == ["forYou", "trending", "category_400", "favorites"])
    }

    @Test func `a failed refresh keeps the cards and shows an inline error`() async {
        let api = FakeBrowseAPI()
        api.feed[.trending] = .success(ModelPage(items: cards(0..<3), nextOffset: 3))
        let feed = FeedList(gateway: FakeModelsGateway(api: api), kind: .trending)
        await feed.reload()
        api.feed[.trending] = .failure(BridgeError.server(status: 502, message: ""))
        await feed.reload()
        #expect(feed.list.items.count == 3 && feed.list.phase == .loaded && feed.list.inlineError != nil && feed.list.nextOffset == 3)
        api.feed[.trending] = .success(ModelPage(items: cards(0..<2)))
        await feed.reload()
        #expect(feed.list.items.count == 2 && feed.list.inlineError == nil)
    }

    @Test func `for you says when the bridge served trending instead`() async throws {
        let page = try JSONDecoder().decode(ModelPage.self, from: Data(#"{"items":[],"source":"Trending"}"#.utf8))
        #expect(page.source == "Trending")
        let api = FakeBrowseAPI()
        api.feed[.recommended] = .success(ModelPage(items: cards(0..<2), source: "Trending"))
        let forYou = FeedList(gateway: FakeModelsGateway(api: api), kind: .recommended)
        await forYou.reload()
        #expect(forYou.servedTrending)
        api.feed[.recommended] = .success(ModelPage(items: cards(0..<2), source: "Foryou"))
        await forYou.reload()
        #expect(!forYou.servedTrending)
        api.feed[.trending] = .success(ModelPage(items: cards(0..<2), source: "Trending"))
        let trending = FeedList(gateway: FakeModelsGateway(api: api), kind: .trending)
        await trending.reload()
        #expect(!trending.servedTrending)
    }

    @Test func `a cancelled refresh is silent and keeps the cards`() async {
        let api = FakeBrowseAPI()
        api.feed[.trending] = .success(ModelPage(items: cards(0..<3), nextOffset: 3))
        let feed = FeedList(gateway: FakeModelsGateway(api: api), kind: .trending)
        await feed.reload()
        for error in [URLError(.cancelled) as any Error, CancellationError()] {
            api.feed[.trending] = .failure(error)
            await feed.reload()
            #expect(feed.list.items.count == 3 && feed.list.phase == .loaded && feed.list.inlineError == nil)
        }
    }

    @Test func `image widths snap up to the sizes the bridge allows`() {
        #expect(ModelImageWidth.snap(points: 190) == 400)
        #expect(ModelImageWidth.snap(points: 28) == 200)
        #expect(ModelImageWidth.snap(points: 350) == 800)
        #expect(ModelImageWidth.snap(points: 900) == 1200)
    }

    @Test func `profile status decodes the live shape and drives print`() throws {
        let json = #"""
        [{"instance_id":1,"title":"a","plates":3,"filaments":[{"type":"PLA","color":"00FF00","grams":20.5}],"status":"ready","printer_name":"H2D","nozzle_diameter":0.8},
         {"instance_id":2,"title":"b","status":"reslice_needed","printer_name":"A1","nozzle_diameter":0.4},
         {"instance_id":3,"title":"c","status":"other_printer","printer_name":"A1","nozzle_diameter":0.4},
         {"instance_id":4,"title":"d","status":"nozzle_mismatch","printer_name":"H2D","nozzle_diameter":0.4},
         {"instance_id":5,"title":"legacy","h2d_compatible":true}]
        """#
        let p = try JSONDecoder().decode([ModelProfile].self, from: Data(json.utf8))
        #expect(p.map(\.status) == [.ready, .resliceNeeded, .otherPrinter, .nozzleMismatch, .ready])
        #expect(p[0].plates == 3 && ModelProfileRow.filamentText(p[0].filaments[0]) == "PLA 21 g")
        #expect(ModelDetailModel.printBlocker(p[0]) != nil && ModelDetailModel.printBlocker(p[4]) != nil)
        #expect(p[1...3].allSatisfy { ModelDetailModel.printBlocker($0) != nil })
        #expect(ModelProfileRow.badgeText(p[2]).contains("A1") && ModelProfileRow.slicedFor(p[2]) == "A1 · 0.4")
    }

    @Test func `login errors ask for the device login`() async {
        let api = FakeBrowseAPI()
        api.feed[.trending] = .failure(BridgeError.loginRequired)
        let gateway = FakeModelsGateway(api: api)
        let home = ModelsHomeModel(gateway: gateway)
        await home.load()
        #expect(gateway.loginRequests >= 1)
    }

    @Test func `search waits for a pause and sends only the last text`() async {
        let api = FakeBrowseAPI()
        api.searchResult = .success(ModelPage(items: cards(0..<2)))
        let search = ModelsSearchModel(gateway: FakeModelsGateway(api: api), debounce: .milliseconds(30))
        search.query = "b"
        search.query = "be"
        search.query = "  bench  "
        await search.settle()
        #expect(api.searches == ["bench||0"])
        #expect(search.list.items.count == 2)
        search.sort = .likes
        await search.settle()
        #expect(api.searches.last == "bench|likeCount|0")
        search.query = "   "
        #expect(search.list.isEmpty && !search.isSearching)
    }

    @Test func `search failure keeps a retryable message`() async {
        let api = FakeBrowseAPI()
        api.searchResult = .failure(BridgeError.server(status: 502, message: "x"))
        let search = ModelsSearchModel(gateway: FakeModelsGateway(api: api), debounce: .milliseconds(1))
        search.query = "x"
        await search.settle()
        #expect(search.list.phase == .failed("MakerWorld is not reachable right now. Try again later.", needsAccount: false))
    }

    @Test func `favorites list loads`() async {
        let api = FakeBrowseAPI()
        api.favorites = .success(ModelPage(items: cards(0..<1)))
        let model = ModelsFavoritesModel(gateway: FakeModelsGateway(api: api))
        await model.reload()
        #expect(model.list.items.count == 1 && model.list.phase == .loaded)
    }
}

private let profileOK = ModelProfile(instanceID: 7, title: "0.4", h2dCompatible: true)
private let profileNozzle = ModelProfile(instanceID: 8, title: "0.8", nozzleMismatch: true)
private let profileNo = ModelProfile(instanceID: 9, title: "P1")

@Suite @MainActor struct ModelDetailLogicTests {
    private func detail(_ profiles: [ModelProfile], favorited: Bool = false) -> ModelDetail {
        ModelDetail(id: 42, title: "Box", author: ModelAuthor(name: "Ann"), favorited: favorited, profiles: profiles)
    }

    @Test func `picks the profile that fits the printer`() async {
        let api = FakeBrowseAPI()
        api.detail = .success(detail([profileNo, profileNozzle, profileOK]))
        let model = ModelDetailModel(id: 42, gateway: FakeModelsGateway(api: api))
        await model.load()
        #expect(model.selectedInstance == 7)
        #expect(ModelDetailModel.printBlocker(profileOK) != nil)
        #expect(ModelDetailModel.printBlocker(profileOK)?.contains("coming soon") == false)
        #expect(ModelDetailModel.printBlocker(profileOK)?.contains("NAS slicer") == true)
        #expect(ModelDetailModel.printBlocker(profileNozzle)?.contains("nozzle") == true)
        #expect(ModelDetailModel.printBlocker(profileNo)?.contains("H2D") == true)
    }

    @Test func `missing model gives a dutch message`() async {
        let model = ModelDetailModel(id: 1, gateway: FakeModelsGateway())
        await model.load()
        #expect(model.phase == .failed("This model was not found on MakerWorld.", needsAccount: false))
    }

    @Test func `favorite flips at once and is put back on failure`() async {
        let api = FakeBrowseAPI()
        api.detail = .success(detail([profileOK]))
        let model = ModelDetailModel(id: 42, gateway: FakeModelsGateway(api: api))
        await model.load()
        await model.toggleFavorite()
        #expect(model.detail?.favorited == true && api.favoriteCalls == [true])
        api.favoriteFailure = BridgeError.preconditionFailed(code: "token_missing", message: "")
        await model.toggleFavorite()
        #expect(model.detail?.favorited == true)
        #expect(model.favoriteError == "Sign in to MakerWorld to save favorites.")
    }

    @Test func `favorite without device login asks to log in`() async {
        let api = FakeBrowseAPI()
        api.detail = .success(detail([profileOK]))
        let gateway = FakeModelsGateway(api: api)
        let model = ModelDetailModel(id: 42, gateway: gateway)
        await model.load()
        gateway.canControl = false
        await model.toggleFavorite()
        #expect(gateway.loginRequests == 1 && api.favoriteCalls.isEmpty)
    }
}

@Suite @MainActor struct ModelsAccountTests {
    private func make(_ results: [Result<MakerWorldLoginResult, any Error>]) -> (ModelsAccountModel, FakeBrowseAPI) {
        let api = FakeBrowseAPI()
        api.loginResults = results
        let model = ModelsAccountModel(gateway: FakeModelsGateway(api: api))
        model.account = " me@example.com "
        model.password = "pw"
        return (model, api)
    }

    @Test func `login success clears the password`() async {
        let (model, api) = make([.success(MakerWorldLoginResult(status: .ok, tokenSet: true))])
        #expect(model.canSubmit)
        await model.submit()
        #expect(model.password.isEmpty && model.tokenSet == true && model.message?.isError == false)
        #expect(api.logins.first?.0 == "me@example.com" && api.logins.first?.2 == nil)
    }

    @Test func `email code step keeps the password and sends the code`() async {
        let (model, api) = make([.success(MakerWorldLoginResult(status: .codeRequired, tokenSet: false)),
                                 .success(MakerWorldLoginResult(status: .ok, tokenSet: true))])
        await model.submit()
        #expect(model.step == .emailCode && model.password == "pw" && !model.canSubmit)
        model.code = "123456"
        await model.submit()
        #expect(api.logins.last?.2 == "123456" && model.step == .credentials && model.password.isEmpty)
    }

    @Test func `authenticator step needs only the code`() async {
        let (model, _) = make([.success(MakerWorldLoginResult(status: .tfaRequired, tokenSet: false))])
        await model.submit()
        model.password = ""
        model.code = "654321"
        #expect(model.step == .authenticatorCode && model.canSubmit)
    }

    @Test func `captcha offers the token paste`() async {
        let (model, api) = make([.success(MakerWorldLoginResult(status: .captchaRequired, tokenSet: false))])
        await model.submit()
        #expect(model.step == .captcha && model.password.isEmpty)
        model.pastedToken = " tok "
        await model.savePastedToken()
        #expect(api.tokens == ["tok"] && model.step == .credentials && model.pastedToken.isEmpty)
    }

    @Test func `wrong credentials restart the flow`() async {
        let (model, _) = make([.failure(BridgeError.invalidCredentials)])
        await model.submit()
        #expect(model.step == .credentials && model.message?.isError == true)
    }

    @Test func `closing the sheet wipes secrets`() {
        let (model, _) = make([])
        model.code = "1"
        model.pastedToken = "t"
        model.clearSecrets()
        #expect(model.password.isEmpty && model.code.isEmpty && model.pastedToken.isEmpty)
    }

    @Test func `no device login blocks submit`() {
        let gateway = FakeModelsGateway()
        gateway.canControl = false
        let model = ModelsAccountModel(gateway: gateway)
        model.account = "a"
        model.password = "b"
        #expect(!model.canSubmit)
    }
}
