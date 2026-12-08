import Foundation
import Observation

/// Paste a MakerWorld link, pick a profile, follow the import into printer storage.
@Observable
final class MakerWorldImportModel {
    enum Phase: Equatable {
        case idle
        case resolving
        case resolved(MakerWorldModel)
        case importing(title: String, fraction: Double?, stage: String)
        /// On the printer; `file` can go to the print sheet.
        case finished(file: PrinterFile)
        case failed(String)
    }

    static let maxPolls = 15 * 60

    var urlText = ""
    var selectedInstance: Int64?
    private(set) var phase: Phase = .idle

    let gateway: any MakerWorldGateway
    private let onFinished: @MainActor () -> Void
    private let pollInterval: Duration

    init(gateway: any MakerWorldGateway, onFinished: @escaping @MainActor () -> Void = {},
         pollInterval: Duration = .seconds(1)) {
        self.pollInterval = pollInterval
        self.gateway = gateway
        self.onFinished = onFinished
    }

    var canResolve: Bool {
        let t = urlText.trimmingCharacters(in: .whitespacesAndNewlines)
        return !t.isEmpty && phase != .resolving && !isImporting
    }

    var isImporting: Bool { if case .importing = phase { true } else { false } }

    func resolve() async {
        let text = urlText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard Self.looksLikeModelLink(text) else {
            phase = .failed(String(localized: "This is not a MakerWorld link. Paste an address like https://makerworld.com/en/models/123456."))
            return
        }
        guard gateway.canControl else {
            gateway.requestLogin()
            phase = .failed(BridgeError.loginRequired.errorDescription ?? String(localized: "Sign in to continue."))
            return
        }
        phase = .resolving
        do {
            let model = try await gateway.call { try await $0.makerWorldModel(url: text) }
            selectedInstance = model.profiles.first { $0.profileID == model.selectedProfileID }?.instanceID ?? model.profiles.first?.instanceID
            phase = .resolved(model)
        } catch {
            if (error as? BridgeError)?.requiresLogin == true { gateway.requestLogin() }
            phase = .failed(Self.message(for: error))
        }
    }

    func startImport() async {
        guard case .resolved(let model) = phase, let instance = selectedInstance else { return }
        await runImport(title: model.title, instance: instance, whenCancelled: .resolved(model))
    }

    /// Imports one profile of a model the Models tab already knows, without pasting a link.
    func importProfile(title: String, instanceID: Int64) async {
        selectedInstance = instanceID
        await runImport(title: title, instance: instanceID, whenCancelled: .idle)
    }

    private func runImport(title: String, instance: Int64, whenCancelled: Phase) async {
        guard gateway.canControl else {
            gateway.requestLogin()
            return
        }
        phase = .importing(title: title, fraction: nil, stage: String(localized: "Downloading from MakerWorld"))
        do {
            var job = try await gateway.call { try await $0.startMakerWorldImport(instanceID: instance) }
            var polls = 0
            while job.state != .uploading && job.state != .failed {
                polls += 1
                guard polls <= Self.maxPolls else { throw MakerWorldError.timeout }
                try await Task.sleep(for: pollInterval)
                job = try await gateway.call { [id = job.id] in try await $0.makerWorldImport(id: id) }
                phase = .importing(title: title, fraction: nil, stage: job.state == .validating ? String(localized: "Checking file") : String(localized: "Downloading from MakerWorld"))
            }
            if job.state == .failed { throw MakerWorldError.failed(job.error ?? String(localized: "Import failed."), code: job.errorCode) }
            guard let uploadID = job.uploadID else { throw BridgeError.invalidResponse }
            try await followUpload(id: uploadID, storage: job.storage ?? .usb, title: title)
        } catch is CancellationError {
            phase = whenCancelled
        } catch {
            if (error as? BridgeError)?.requiresLogin == true { gateway.requestLogin() }
            phase = .failed(Self.message(for: error))
        }
    }

    private func followUpload(id: String, storage: FileStorage, title: String) async throws {
        var polls = 0
        var failures = 0
        while polls < Self.maxPolls {
            polls += 1
            do {
                let up = try await gateway.call { try await $0.uploadStatus(id: id) }
                failures = 0
                switch up.state {
                case .done:
                    phase = .finished(file: PrinterFile(name: up.name, size: up.bytesTotal, modified: nil, kind: .threeMF, printable: true,
                                                                storage: up.storage ?? storage))
                    onFinished()
                    return
                case .failed:
                    throw MakerWorldError.failed(up.error ?? String(localized: "Sending to the printer failed."), code: nil)
                default:
                    let f = up.bytesTotal > 0 ? Double(up.bytesSent) / Double(up.bytesTotal) : nil
                    phase = .importing(title: title, fraction: f, stage: String(localized: "Sending to the printer"))
                }
            } catch let error as MakerWorldError {
                throw error
            } catch {
                failures += 1
                if failures >= 3 { throw error }
            }
            try await Task.sleep(for: pollInterval)
        }
        throw MakerWorldError.timeout
    }

    func reset() {
        phase = .idle
        selectedInstance = nil
    }

    func backToProfiles(_ model: MakerWorldModel) { phase = .resolved(model) }

    static func looksLikeModelLink(_ text: String) -> Bool {
        guard let url = URL(string: text), url.scheme == "https", let host = url.host()?.lowercased() else { return false }
        return (host == "makerworld.com" || host == "www.makerworld.com") && url.path.contains("/models/")
    }

    static func message(for error: any Error) -> String {
        if let bridge = error as? BridgeError, bridge.requiresLogin { return bridge.errorDescription ?? String(localized: "Sign in to continue.") }
        if let e = error as? MakerWorldError { return e.errorDescription ?? String(localized: "Import failed.") }
        if case BridgeError.preconditionFailed(let code, _) = error {
            switch code {
            case "token_missing": return String(localized: "Sign in to MakerWorld first: Settings, MakerWorld account.")
            case "token_rejected": return String(localized: "Your MakerWorld sign-in has expired. Sign in again: Settings, MakerWorld account.")
            default: break
            }
        }
        switch error {
        case BridgeError.notFound: return String(localized: "This model or profile was not found on MakerWorld.")
        case BridgeError.conflict: return String(localized: "A file with this name already exists on the printer.")
        case BridgeError.tooManyRequests: return String(localized: "Please wait: MakerWorld or the bridge is getting too many requests.")
        case BridgeError.server(502, _): return String(localized: "MakerWorld is not reachable right now. Try again later.")
        case BridgeError.server(503, _): return String(localized: "An import is already running. Wait until it finishes.")
        default: return (error as? LocalizedError)?.errorDescription ?? String(localized: "Import failed.")
        }
    }
}

enum MakerWorldError: LocalizedError, Equatable {
    case failed(String, code: String?)
    case timeout

    var errorDescription: String? {
        switch self {
        case .timeout: String(localized: "This is taking too long. Check the bridge and try again.")
        case .failed(let message, let code):
            switch code {
            case "token_rejected": String(localized: "Your MakerWorld sign-in has expired. Sign in again: Settings, MakerWorld account.")
            case "not_printable": String(localized: "This profile has no pre-processed (sliced) file that can be printed from the USB stick. Choose another profile.")
            case "too_large": String(localized: "The file is too large (maximum 95 MB).")
            case "conflict": String(localized: "A file with this name already exists on the printer.")
            case "no_storage": String(localized: "There is no USB stick in the printer.")
            case "rate_limited": String(localized: "MakerWorld limits the number of requests. Try again later.")
            case "printer_unavailable", "not_configured": String(localized: "The printer is not reachable.")
            default: message
            }
        }
    }
}
