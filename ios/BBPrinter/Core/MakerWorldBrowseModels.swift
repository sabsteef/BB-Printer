import Foundation

/// One model in a grid (bridge `/api/v1/makerworld/feed`, `/search`, `/favorites`).
nonisolated struct ModelCard: Codable, Sendable, Equatable, Hashable, Identifiable {
    let id: Int64
    let title: String
    let coverURL: URL?
    let author: String?
    let likes: Int
    let downloads: Int
    let prints: Int
    /// True when the bridge marks the model as printable on the H2D as is; shown as a badge on the card.
    let h2dCompatible: Bool

    enum CodingKeys: String, CodingKey {
        case id, title, author, likes, downloads, prints
        case coverURL = "cover_url"
        case h2dCompatible = "h2d_compatible"
    }

    init(id: Int64, title: String, coverURL: URL? = nil, author: String? = nil, likes: Int = 0, downloads: Int = 0, prints: Int = 0,
         h2dCompatible: Bool = false) {
        self.h2dCompatible = h2dCompatible
        self.id = id
        self.title = title
        self.coverURL = coverURL
        self.author = author
        self.likes = likes
        self.downloads = downloads
        self.prints = prints
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(Int64.self, forKey: .id)
        title = try c.decodeIfPresent(String.self, forKey: .title) ?? ""
        coverURL = try? c.decodeIfPresent(URL.self, forKey: .coverURL)
        author = try c.decodeIfPresent(String.self, forKey: .author)
        likes = try c.decodeIfPresent(Int.self, forKey: .likes) ?? 0
        downloads = try c.decodeIfPresent(Int.self, forKey: .downloads) ?? 0
        prints = try c.decodeIfPresent(Int.self, forKey: .prints) ?? 0
        h2dCompatible = try c.decodeIfPresent(Bool.self, forKey: .h2dCompatible) ?? false
    }
}

nonisolated struct ModelPage: Decodable, Sendable, Equatable {
    let items: [ModelCard]
    let total: Int
    let offset: Int
    /// 0 when there is no further page.
    let nextOffset: Int
    /// The feed the page really comes from; the bridge serves "Trending" when For you is empty.
    let source: String?

    enum CodingKeys: String, CodingKey {
        case items, total, offset, source
        case nextOffset = "next_offset"
    }

    init(items: [ModelCard], total: Int = 0, offset: Int = 0, nextOffset: Int = 0, source: String? = nil) {
        self.items = items
        self.total = total
        self.offset = offset
        self.nextOffset = nextOffset
        self.source = source
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        items = try c.decodeIfPresent([ModelCard].self, forKey: .items) ?? []
        total = try c.decodeIfPresent(Int.self, forKey: .total) ?? 0
        offset = try c.decodeIfPresent(Int.self, forKey: .offset) ?? 0
        nextOffset = try c.decodeIfPresent(Int.self, forKey: .nextOffset) ?? 0
        source = try c.decodeIfPresent(String.self, forKey: .source)
    }
}

nonisolated struct ModelCompat: Decodable, Sendable, Equatable, Hashable {
    let printer: String
    let nozzleDiameter: Double

    enum CodingKeys: String, CodingKey {
        case printer
        case nozzleDiameter = "nozzle_diameter"
    }

    init(printer: String, nozzleDiameter: Double) {
        self.printer = printer
        self.nozzleDiameter = nozzleDiameter
    }
}

nonisolated struct ModelFilament: Decodable, Sendable, Equatable, Hashable {
    let type: String
    /// RRGGBB or RRGGBBAA, no "#"; nil when unknown.
    let color: String?
    let name: String?
    let grams: Double
}

/// How a profile relates to the connected printer (decided by the bridge).
nonisolated enum ProfileStatus: String, Sendable, Equatable {
    case ready, nozzleMismatch = "nozzle_mismatch", resliceNeeded = "reslice_needed", otherPrinter = "other_printer"
}

/// One printable variant of a model with its print facts. `h2dCompatible` is decided by the bridge.
nonisolated struct ModelProfile: Decodable, Sendable, Equatable, Identifiable {
    let instanceID: Int64
    let profileID: Int64
    let title: String
    let coverURL: URL?
    let plates: Int
    let printSeconds: Int
    let weightGrams: Double
    let needsAMS: Bool
    let filaments: [ModelFilament]
    let compatibility: [ModelCompat]
    let h2dCompatible: Bool
    /// Sliced for the H2D, but for a nozzle size that is not mounted now.
    let nozzleMismatch: Bool
    let status: ProfileStatus
    /// What the profile was sliced for, e.g. "A1" and 0.4.
    let printerName: String?
    let nozzleDiameter: Double

    var id: Int64 { instanceID }

    enum CodingKeys: String, CodingKey {
        case title, plates, filaments, compatibility
        case instanceID = "instance_id"
        case profileID = "profile_id"
        case coverURL = "cover_url"
        case printSeconds = "print_seconds"
        case weightGrams = "weight_grams"
        case needsAMS = "needs_ams"
        case h2dCompatible = "h2d_compatible"
        case nozzleMismatch = "nozzle_mismatch"
        case status
        case printerName = "printer_name"
        case nozzleDiameter = "nozzle_diameter"
    }

    init(instanceID: Int64, profileID: Int64 = 0, title: String, coverURL: URL? = nil, plates: Int = 1, printSeconds: Int = 0,
         weightGrams: Double = 0, needsAMS: Bool = false, filaments: [ModelFilament] = [], compatibility: [ModelCompat] = [],
         h2dCompatible: Bool = false, nozzleMismatch: Bool = false, status: ProfileStatus? = nil, printerName: String? = nil,
         nozzleDiameter: Double = 0) {
        self.status = status ?? Self.derivedStatus(h2dCompatible: h2dCompatible, nozzleMismatch: nozzleMismatch)
        self.printerName = printerName
        self.nozzleDiameter = nozzleDiameter
        self.instanceID = instanceID
        self.profileID = profileID
        self.title = title
        self.coverURL = coverURL
        self.plates = plates
        self.printSeconds = printSeconds
        self.weightGrams = weightGrams
        self.needsAMS = needsAMS
        self.filaments = filaments
        self.compatibility = compatibility
        self.h2dCompatible = h2dCompatible
        self.nozzleMismatch = nozzleMismatch
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        instanceID = try c.decode(Int64.self, forKey: .instanceID)
        profileID = try c.decodeIfPresent(Int64.self, forKey: .profileID) ?? 0
        title = try c.decodeIfPresent(String.self, forKey: .title) ?? ""
        coverURL = try? c.decodeIfPresent(URL.self, forKey: .coverURL)
        plates = try c.decodeIfPresent(Int.self, forKey: .plates) ?? 0
        printSeconds = try c.decodeIfPresent(Int.self, forKey: .printSeconds) ?? 0
        weightGrams = try c.decodeIfPresent(Double.self, forKey: .weightGrams) ?? 0
        needsAMS = try c.decodeIfPresent(Bool.self, forKey: .needsAMS) ?? false
        filaments = try c.decodeIfPresent([ModelFilament].self, forKey: .filaments) ?? []
        compatibility = try c.decodeIfPresent([ModelCompat].self, forKey: .compatibility) ?? []
        h2dCompatible = try c.decodeIfPresent(Bool.self, forKey: .h2dCompatible) ?? false
        nozzleMismatch = try c.decodeIfPresent(Bool.self, forKey: .nozzleMismatch) ?? false
        status = (try c.decodeIfPresent(String.self, forKey: .status)).flatMap(ProfileStatus.init(rawValue:))
            ?? Self.derivedStatus(h2dCompatible: h2dCompatible, nozzleMismatch: nozzleMismatch)
        printerName = try c.decodeIfPresent(String.self, forKey: .printerName)
        nozzleDiameter = try c.decodeIfPresent(Double.self, forKey: .nozzleDiameter) ?? 0
    }

    /// For an older bridge that only sends the two flags.
    private static func derivedStatus(h2dCompatible: Bool, nozzleMismatch: Bool) -> ProfileStatus {
        h2dCompatible ? .ready : (nozzleMismatch ? .nozzleMismatch : .otherPrinter)
    }
}

nonisolated struct ModelAuthor: Decodable, Sendable, Equatable {
    let name: String
    let avatarURL: URL?

    enum CodingKeys: String, CodingKey {
        case name
        case avatarURL = "avatar_url"
    }

    init(name: String, avatarURL: URL? = nil) {
        self.name = name
        self.avatarURL = avatarURL
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        avatarURL = try? c.decodeIfPresent(URL.self, forKey: .avatarURL)
    }
}

nonisolated struct ModelDetail: Decodable, Sendable, Equatable, Identifiable {
    let id: Int64
    let title: String
    let author: ModelAuthor
    let images: [URL]
    /// Plain text; the bridge strips markup.
    let description: String
    let likes: Int
    let downloads: Int
    let prints: Int
    var favorited: Bool
    let profiles: [ModelProfile]
    let h2dCompatible: Bool

    enum CodingKeys: String, CodingKey {
        case id, title, author, images, description, likes, downloads, prints, favorited, profiles
        case h2dCompatible = "h2d_compatible"
    }

    init(id: Int64, title: String, author: ModelAuthor, images: [URL] = [], description: String = "", likes: Int = 0,
         downloads: Int = 0, prints: Int = 0, favorited: Bool = false, profiles: [ModelProfile] = [], h2dCompatible: Bool = false) {
        self.id = id
        self.title = title
        self.author = author
        self.images = images
        self.description = description
        self.likes = likes
        self.downloads = downloads
        self.prints = prints
        self.favorited = favorited
        self.profiles = profiles
        self.h2dCompatible = h2dCompatible
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(Int64.self, forKey: .id)
        title = try c.decodeIfPresent(String.self, forKey: .title) ?? ""
        author = try c.decodeIfPresent(ModelAuthor.self, forKey: .author) ?? ModelAuthor(name: "")
        images = (try? c.decodeIfPresent([URL].self, forKey: .images)) ?? []
        description = try c.decodeIfPresent(String.self, forKey: .description) ?? ""
        likes = try c.decodeIfPresent(Int.self, forKey: .likes) ?? 0
        downloads = try c.decodeIfPresent(Int.self, forKey: .downloads) ?? 0
        prints = try c.decodeIfPresent(Int.self, forKey: .prints) ?? 0
        favorited = try c.decodeIfPresent(Bool.self, forKey: .favorited) ?? false
        profiles = try c.decodeIfPresent([ModelProfile].self, forKey: .profiles) ?? []
        h2dCompatible = try c.decodeIfPresent(Bool.self, forKey: .h2dCompatible) ?? false
    }
}

/// Where a MakerWorld login stands. Unknown values read as `unknown` so a newer bridge cannot crash the app.
nonisolated enum MakerWorldLoginStatus: String, Sendable, Equatable {
    case ok, codeRequired = "code_required", tfaRequired = "tfa_required", captchaRequired = "captcha_required", unknown
}

nonisolated struct MakerWorldLoginResult: Decodable, Sendable, Equatable {
    let status: MakerWorldLoginStatus
    let tokenSet: Bool

    enum CodingKeys: String, CodingKey {
        case status
        case tokenSet = "token_set"
    }

    init(status: MakerWorldLoginStatus, tokenSet: Bool) {
        self.status = status
        self.tokenSet = tokenSet
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        status = MakerWorldLoginStatus(rawValue: try c.decode(String.self, forKey: .status)) ?? .unknown
        tokenSet = try c.decodeIfPresent(Bool.self, forKey: .tokenSet) ?? false
    }
}

/// A feed the bridge serves: the legacy aliases or any nav key ("Foryou", "category_400", ...).
nonisolated struct ModelFeedKind: Hashable, Sendable {
    let rawValue: String
    static let recommended = ModelFeedKind(rawValue: "recommended")
    static let trending = ModelFeedKind(rawValue: "trending")
    static func nav(_ key: String) -> ModelFeedKind { ModelFeedKind(rawValue: key) }
}

/// A category tab from `GET /api/v1/makerworld/navs`.
nonisolated struct ModelNav: Decodable, Sendable, Equatable, Hashable, Identifiable {
    let key: String
    let name: String
    var id: String { key }

    /// Tabs the app always shows itself.
    var isCategory: Bool { key != "Foryou" && key != "Trending" }
}

/// Search orders; the raw value is the bridge's `sort` parameter ("" keeps the service's relevance order).
nonisolated enum ModelSort: String, Sendable, CaseIterable, Identifiable {
    case relevance = ""
    case trending = "hotScore"
    case downloads = "downloadCount"
    case prints = "printCount"
    case newest = "newUploads"
    case likes = "likeCount"

    var id: String { rawValue }

    var title: String {
        switch self {
        case .relevance: String(localized: "Relevance")
        case .trending: String(localized: "Trending")
        case .downloads: String(localized: "Downloads")
        case .prints: String(localized: "Prints")
        case .newest: String(localized: "Newest")
        case .likes: String(localized: "Likes")
        }
    }
}
