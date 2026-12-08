import Foundation
import Observation

/// First-run wizard: pair with the bridge, sign in, check the printer, optional extras. Also shown after
/// unpairing, and once for a pairing found in the Keychain (it outlives a deleted app, so it may be stale).
@Observable
final class SetupModel {
    enum Step: Int, Comparable {
        case welcome, pair, login, printer, extras, done
        static func < (a: Step, b: Step) -> Bool { a.rawValue < b.rawValue }
    }

    /// Printer as the bridge reports it; nil until checked.
    struct PrinterCheck: Equatable {
        var configured: Bool
        var host: String?
        var connected: Bool
    }

    private(set) var step: Step = .welcome
    /// A pairing kept in the Keychain from before: offered on the welcome step.
    private(set) var found: BridgeConfig?
    /// The found pairing could not be checked (bridge unreachable), so it may be used without a check.
    private(set) var foundUnchecked = false
    private(set) var session: BridgeSession?
    private(set) var printer: PrinterCheck?
    private(set) var isBusy = false
    private(set) var error: String?
    /// Follow-up from unpairing, shown on the welcome step.
    let notice: String?
    var code = ""

    private let makeClient: (BridgeConfig) -> BridgeClient
    private let save: (BridgeConfig) throws -> Void
    private let forget: () throws -> Void

    init(found: BridgeConfig?, notice: String? = nil,
         makeClient: @escaping (BridgeConfig) -> BridgeClient = { BridgeClient(config: $0) },
         save: @escaping (BridgeConfig) throws -> Void = KeychainStore.save,
         forget: @escaping () throws -> Void = KeychainStore.delete) {
        self.found = found
        self.notice = notice
        self.makeClient = makeClient
        self.save = save
        self.forget = forget
    }

    /// The numbered steps shown in the progress line (welcome and done are not counted).
    static let counted: [Step] = [.pair, .login, .printer, .extras]
    var position: Int? { Self.counted.firstIndex(of: step).map { $0 + 1 } }

    func start() { go(.pair) }

    /// Continues with the pairing found in the Keychain, after the bridge confirms it still accepts it.
    func useFound() async {
        guard let found else { return }
        await run {
            let session = BridgeSession(config: found, makeClient: makeClient)
            do {
                try await session.refresh() // also drops a device login the bridge no longer trusts
            } catch BridgeError.unauthorized {
                try dropFound()
                go(.pair)
                throw SetupError.staleFound
            } catch {
                foundUnchecked = true
                throw error
            }
            adopt(session)
        }
    }

    /// Uses the found pairing although the bridge could not be reached; the app shows the connection state itself.
    func useFoundUnchecked() {
        guard let found, foundUnchecked else { return }
        session = BridgeSession(config: found, makeClient: makeClient)
        go(.done)
    }

    /// Drops the pairing found in the Keychain and pairs anew.
    func discardFound() {
        do {
            try dropFound()
            go(.pair)
        } catch {
            self.error = error.localizedDescription
        }
    }

    func pair() async {
        await run {
            let config: BridgeConfig
            do { config = try BridgeConfig.fromPairingCode(code) } catch { throw SetupError.badCode }
            let session = BridgeSession(config: config, makeClient: makeClient)
            do {
                try await session.refresh() // proves address, Cloudflare and token all work
            } catch BridgeError.unauthorized {
                throw SetupError.tokenRefused
            }
            try save(config)
            code = ""
            adopt(session)
        }
    }

    /// Forgets the pairing just made, to pair with another bridge.
    func pairAgain() {
        do {
            try forget()
            session = nil
            go(.pair)
        } catch {
            self.error = SetupError.cannotForget.localizedDescription
        }
    }

    /// After signing in, or skipping it: on to the printer. Runs once, whatever calls it.
    func loginFinished() {
        guard step <= .login else { return }
        go(.printer)
    }

    func checkPrinter() async {
        guard let session, !isBusy else { return }
        await run {
            let settings = try await session.call { try await $0.printer() }
            var connected = false
            if settings.configured { connected = try await session.call { try await $0.state() }.connected }
            try Task.checkCancellation()
            printer = PrinterCheck(configured: settings.configured, host: settings.host, connected: connected)
        }
    }

    func next() {
        switch step {
        case .welcome: go(.pair)
        case .pair: break // only by pairing
        case .login: loginFinished()
        case .printer: go(.extras)
        case .extras: go(.done)
        case .done: break
        }
    }

    func back() {
        switch step {
        case .pair: go(.welcome)
        case .login: pairAgain()
        case .printer: go(.login)
        case .extras: go(.printer)
        case .done: go(.extras)
        case .welcome: break
        }
    }

    private func dropFound() throws {
        do { try forget() } catch { throw SetupError.cannotForget }
        found = nil
        foundUnchecked = false
    }

    private func adopt(_ session: BridgeSession) {
        self.session = session
        if session.isTrusted { go(.printer) } else { go(.login) }
    }

    private func go(_ next: Step) {
        error = nil
        if next == .welcome { code = "" }
        step = next
    }

    private func run(_ work: () async throws -> Void) async {
        isBusy = true
        error = nil
        defer { isBusy = false }
        do { try await work() } catch is CancellationError {
        } catch {
            self.error = error.localizedDescription
        }
    }
}

enum SetupError: LocalizedError, Equatable {
    case badCode, tokenRefused, staleFound, cannotForget

    var errorDescription: String? {
        switch self {
        case .badCode: String(localized: "This is not a pairing code. Copy the whole code from the management page of the bridge.")
        case .tokenRefused: String(localized: "The bridge does not accept this code. Show a new pairing code on the management page and paste that one.")
        case .staleFound: String(localized: "The earlier pairing no longer works with this bridge. Paste a new pairing code.")
        case .cannotForget: String(localized: "The keys could not be erased from the Keychain.")
        }
    }
}
