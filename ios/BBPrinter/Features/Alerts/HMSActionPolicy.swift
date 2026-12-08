import Foundation

/// A follow-up button on a message.
nonisolated struct HMSActionOption: Identifiable, Equatable, Sendable {
    enum Kind: Equatable, Sendable {
        case id(Int)
        case dismiss
    }

    let kind: Kind
    let title: String
    let systemImage: String
    let isDestructive: Bool

    var id: String {
        switch kind {
        case .id(let id): "id-\(id)"
        case .dismiss: "dismiss"
        }
    }

    func request(for message: HMSMessage) -> HMSActionRequest {
        switch kind {
        case .id(let id): .id(id, for: message)
        case .dismiss: .dismiss(message)
        }
    }
}

/// Which buttons a message gets. The bridge does not list them in GET /hms yet, so this mirrors its policy
/// (`HMSAllowedIDs` and the dismiss rule in `commands_hms.go`); when a message carries `actions` those win.
/// The bridge re-checks every request, so a mismatch only costs a refusal text.
nonisolated enum HMSActionPolicy {
    private static let amsModules: Set<String> = ["07", "12", "18"]

    private static func label(for id: Int) -> (String, String)? {
        switch id {
        case 2: (String(localized: "Resume print"), "play.fill")
        case 3: (String(localized: "Resume (defects acceptable)"), "play.fill")
        case 4: (String(localized: "Resume (problem fixed)"), "play.fill")
        case 7: (String(localized: "Filament has been pushed out, continue"), "checkmark.circle")
        case 12: (String(localized: "Filament loaded, resume"), "play.fill")
        case 34: (String(localized: "Resume AMS"), "play.fill")
        case 5: (String(localized: "Stop job"), "stop.fill")
        case 51: (String(localized: "Cancel AMS action"), "xmark.circle")
        default: nil
        }
    }
    private static let destructiveIDs: Set<Int> = [5, 51]

    static func options(for message: HMSMessage, jobState: PrinterStatus.JobState) -> [HMSActionOption] {
        let ids = message.actions.isEmpty ? derivedIDs(for: message, jobState: jobState) : message.actions.map(\.id)
        var options = ids.map(option(id:))
        if message.kind == "print_error", message.actions.isEmpty ? canDismiss(jobState) : true {
            options.append(dismissOption)
        }
        return options
    }

    static var dismissOption: HMSActionOption {
        HMSActionOption(kind: .dismiss, title: String(localized: "Dismiss message"), systemImage: "xmark", isDestructive: false)
    }

    static func option(id: Int) -> HMSActionOption {
        let (title, symbol) = label(for: id) ?? (String(localized: "Action \(id)"), "questionmark.circle")
        return HMSActionOption(kind: .id(id), title: title, systemImage: symbol, isDestructive: destructiveIDs.contains(id))
    }

    /// Dismiss is only offered while idle, finished or failed (a paused error must be resumed or stopped).
    static func canDismiss(_ jobState: PrinterStatus.JobState) -> Bool {
        switch jobState {
        case .idle, .finished, .failed: true
        default: false
        }
    }

    static func isAMSModule(_ message: HMSMessage) -> Bool {
        amsModules.contains(String(message.code.prefix(2)))
    }

    private static func derivedIDs(for message: HMSMessage, jobState: PrinterStatus.JobState) -> [Int] {
        guard jobState == .paused else { return [] }
        switch message.kind {
        case "print_error": return isAMSModule(message) ? [2, 3, 4, 12, 5] : [5]
        case "hms" where isAMSModule(message) && (message.severity == .serious || message.severity == .fatal): return [7, 34, 5]
        default: return []
        }
    }
}
