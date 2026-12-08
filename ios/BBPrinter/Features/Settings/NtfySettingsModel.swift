import Foundation
import Observation

/// Form state for the ntfy push settings on the bridge. The token lives in memory only until it is sent;
/// the bridge never returns it, so the form shows "set" instead.
@Observable
final class NtfySettingsModel {
    enum InputError: LocalizedError, Equatable {
        case server, topic
        var errorDescription: String? {
            switch self {
            case .server: String(localized: "Enter the address of the ntfy server, starting with https:// (or http:// for an address on your own network).")
            case .topic: String(localized: "A topic is 1 to 64 letters, digits, - or _.")
            }
        }
    }

    /// Switchable events in display order.
    static var eventRows: [(title: String, keyPath: WritableKeyPath<NtfyEvents, Bool>)] {
        [
            (String(localized: "Print started"), \.printStarted),
            (String(localized: "Print finished"), \.printFinished),
            (String(localized: "Print failed or stopped"), \.printFailed),
            (String(localized: "Print paused"), \.printPaused),
            (String(localized: "Printer error (serious)"), \.hmsError),
            (String(localized: "Printer warning"), \.hmsWarning),
            (String(localized: "Filament ran out"), \.filamentRunout),
            (String(localized: "New device signed in"), \.newDevice),
            (String(localized: "Sign-in locked"), \.lockout),
        ]
    }

    static var priorities: [(value: Int, title: String)] {
        [
            (1, String(localized: "Minimal")), (2, String(localized: "Low")), (3, String(localized: "Normal")),
            (4, String(localized: "High")), (5, String(localized: "Urgent")),
        ]
    }

    var server = ""
    var topic = ""
    /// New token typed by the user; empty keeps the stored one.
    var tokenInput = ""
    var defaultPriority = 3
    var events = NtfyEvents()
    var attachSnapshot = false
    private(set) var status: NtfySettings?
    private(set) var isBusy = false
    private(set) var message: (text: String, isError: Bool)?

    private let session: BridgeSession

    init(session: BridgeSession) { self.session = session }

    var tokenSet: Bool { status?.tokenSet == true }
    var isConfigured: Bool { status?.configured == true }
    var canSave: Bool { session.isTrusted && !isBusy }
    var canTest: Bool { session.isTrusted && !isBusy && isConfigured }

    var statusText: String {
        guard let status else { return String(localized: "Unknown") }
        return status.configured ? String(localized: "Active") : String(localized: "Not configured")
    }

    /// Mirrors the bridge rules so a typo fails before the request.
    static func normalizedServer(_ raw: String) -> String? {
        var text = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        while text.hasSuffix("/") { text.removeLast() }
        guard let url = URL(string: text), let scheme = url.scheme?.lowercased(),
              scheme == "https" || scheme == "http", url.host() != nil else { return nil }
        return text
    }

    static func isValidTopic(_ topic: String) -> Bool {
        (1...64).contains(topic.count) && topic.allSatisfy { $0.isASCII && ($0.isLetter || $0.isNumber || $0 == "-" || $0 == "_") }
    }

    static var tokenRequiredText: String { String(localized: "re-enter the token when using a different server address") }

    /// Shown instead of the form data while this device is not logged in.
    var loginHint: String? { session.isTrusted ? nil : String(localized: "Sign in to set up notifications") }

    func load() async {
        guard session.isTrusted else { return }
        guard let loaded = try? await session.call({ try await $0.ntfySettings() }) else { return }
        adopt(loaded)
    }

    func save() async {
        guard let host = Self.normalizedServer(server) else { return fail(InputError.server) }
        let name = topic.trimmingCharacters(in: .whitespaces)
        guard Self.isValidTopic(name) else { return fail(InputError.topic) }
        let typed = tokenInput.trimmingCharacters(in: .whitespacesAndNewlines)
        if typed.isEmpty, tokenSet, let stored = status?.server, stored != host {
            return fail(message: Self.tokenRequiredText)
        }
        let upload = NtfyUpload(server: host, topic: name, token: typed.isEmpty ? .keep : .set(typed),
                                defaultPriority: defaultPriority, events: events, attachSnapshotOnFinish: attachSnapshot)
        await run {
            let saved = try await self.session.call { try await $0.setNtfy(upload) }
            self.adopt(saved)
            self.message = (String(localized: "Saved."), false)
        }
    }

    /// Removes only the token, keeping server and topic.
    func removeToken() async {
        guard let host = Self.normalizedServer(server), Self.isValidTopic(topic) else { return fail(InputError.server) }
        let upload = NtfyUpload(server: host, topic: topic, token: .clear, defaultPriority: defaultPriority,
                                events: events, attachSnapshotOnFinish: attachSnapshot)
        await run {
            self.adopt(try await self.session.call { try await $0.setNtfy(upload) })
            self.message = (String(localized: "Token removed from the bridge."), false)
        }
    }

    func delete() async {
        await run {
            try await self.session.call { try await $0.deleteNtfy() }
            self.adopt(NtfySettings(configured: false, server: "", topic: "", tokenSet: false, defaultPriority: 3,
                                    events: NtfyEvents(), attachSnapshotOnFinish: false))
            self.message = (String(localized: "Push notifications are off."), false)
        }
    }

    func sendTest() async {
        await run {
            try await self.session.call { try await $0.sendNtfyTest() }
            self.message = (String(localized: "Test notification sent. Check the ntfy app."), false)
        }
    }

    private func adopt(_ settings: NtfySettings) {
        status = settings
        server = settings.server
        topic = settings.topic
        defaultPriority = settings.defaultPriority
        events = settings.events
        attachSnapshot = settings.attachSnapshotOnFinish
        tokenInput = ""
    }

    private func run(_ work: () async throws -> Void) async {
        isBusy = true
        defer { isBusy = false }
        do {
            try await work()
        } catch {
            // A rejected device token opens the login sheet instead of an inline error.
            if (error as? BridgeError)?.requiresLogin != true { fail(error) }
        }
    }

    private func fail(_ error: any Error) {
        message = (error.localizedDescription, true)
    }

    private func fail(message text: String) {
        message = (text, true)
    }
}
