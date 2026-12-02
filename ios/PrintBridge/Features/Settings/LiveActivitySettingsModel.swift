import Foundation
import Observation

/// Form state for the APNs key the bridge uses to push Live Activity updates.
/// The `.p8` text lives in memory only until it is sent; it is never stored on the device or logged.
@Observable
final class LiveActivitySettingsModel {
    enum Environment: String, CaseIterable, Identifiable {
        case development = "sandbox"
        case production

        var id: String { rawValue }
        var title: String { self == .development ? String(localized: "Development") : String(localized: "Production") }

        static var appDefault: Environment {
            #if DEBUG
            .development
            #else
            .production
            #endif
        }
    }

    enum InputError: LocalizedError, Equatable {
        case keyID, teamID, keyFile, tooLarge, unreadable
        var errorDescription: String? {
            switch self {
            case .keyID: String(localized: "The Key ID is 10 letters and digits.")
            case .teamID: String(localized: "The Team ID is 10 letters and digits.")
            case .keyFile: String(localized: "This does not look like an Apple .p8 key.")
            case .tooLarge: String(localized: "The file is too large to be a key.")
            case .unreadable: String(localized: "The file could not be read.")
            }
        }
    }

    static let maxKeyBytes = 4096

    var keyID = ""
    var teamID: String
    var environment: Environment
    private(set) var keyFileName: String?
    private(set) var status: APNsSettings?
    private(set) var isBusy = false
    private(set) var message: (text: String, isError: Bool)?
    private var p8 = ""

    let bundleID: String
    private let session: BridgeSession

    init(session: BridgeSession, bundleID: String = Bundle.main.bundleIdentifier ?? "",
         teamID: String = LiveActivitySettingsModel.appTeamID(), environment: Environment = .appDefault) {
        self.session = session
        self.bundleID = bundleID
        self.teamID = teamID
        self.environment = environment
    }

    /// The signing team baked into Info.plist at build time; empty when the build has none.
    static func appTeamID(bundle: Bundle = .main) -> String {
        let value = (bundle.object(forInfoDictionaryKey: "PrintBridgeTeamID") as? String) ?? ""
        return value.contains("$") ? "" : value
    }

    /// "AuthKey_ABCDE12345.p8" -> "ABCDE12345"
    static func keyID(fromFilename name: String) -> String? {
        let stem = name.replacing(/\.p8$/, with: "")
        guard stem.hasPrefix("AuthKey_") else { return nil }
        let id = String(stem.dropFirst("AuthKey_".count))
        return isAppleID(id) ? id : nil
    }

    static func isAppleID(_ value: String) -> Bool {
        value.count == 10 && value.allSatisfy { $0.isASCII && ($0.isLetter || $0.isNumber) }
    }

    var environmentWarning: String? {
        status?.environmentMismatchSuspected == true
            ? String(localized: "Environment looks wrong: choose Development for this test build.") : nil
    }

    var hasKeyFile: Bool { !p8.isEmpty }
    var isConfigured: Bool { status?.configured == true }
    var canSave: Bool { session.isTrusted && hasKeyFile && !isBusy }

    var statusText: String {
        guard let status else { return String(localized: "Unknown") }
        guard status.configured else { return String(localized: "Not configured") }
        let env = Environment(rawValue: status.environment ?? "")?.title ?? String(localized: "Unknown")
        return String(localized: "Active (\(env))")
    }

    /// Takes the raw bytes of a chosen file. Throws when it cannot be an APNs key.
    func importKey(_ data: Data, fileName: String) throws {
        guard data.count <= Self.maxKeyBytes else { throw InputError.tooLarge }
        guard let text = String(data: data, encoding: .utf8) else { throw InputError.unreadable }
        guard text.contains("BEGIN PRIVATE KEY") else { throw InputError.keyFile }
        p8 = text
        keyFileName = fileName
        if let id = Self.keyID(fromFilename: fileName) { keyID = id }
        message = nil
    }

    func load() async {
        guard let loaded = try? await session.call({ try await $0.apnsSettings() }) else { return }
        status = loaded
        if loaded.configured {
            if let key = loaded.keyID, keyID.isEmpty { keyID = key }
            if let team = loaded.teamID, !team.isEmpty { teamID = team }
            if let env = Environment(rawValue: loaded.environment ?? "") { environment = env }
        }
    }

    func save() async {
        let key = keyID.trimmingCharacters(in: .whitespaces)
        let team = teamID.trimmingCharacters(in: .whitespaces)
        guard Self.isAppleID(key) else { return fail(InputError.keyID) }
        guard Self.isAppleID(team) else { return fail(InputError.teamID) }
        guard hasKeyFile else { return fail(InputError.keyFile) }
        let upload = APNsUpload(keyID: key, teamID: team, bundleID: bundleID,
                                environment: environment.rawValue, p8: p8)
        await run {
            try await self.session.call { try await $0.setAPNs(upload) }
            self.p8 = ""
            self.keyFileName = nil
            self.message = (String(localized: "Saved. The bridge can now send Live Activity updates."), false)
        }
    }

    func delete() async {
        await run {
            try await self.session.call { try await $0.deleteAPNs() }
            self.message = (String(localized: "Key removed from the bridge."), false)
        }
    }

    private func run(_ work: () async throws -> Void) async {
        isBusy = true
        defer { isBusy = false }
        do {
            try await work()
            status = try? await session.call { try await $0.apnsSettings() }
        } catch {
            // A rejected device token opens the login sheet instead of an inline error.
            if (error as? BridgeError)?.requiresLogin != true { fail(error) }
        }
    }

    private func fail(_ error: any Error) {
        message = (error.localizedDescription, true)
    }
}
