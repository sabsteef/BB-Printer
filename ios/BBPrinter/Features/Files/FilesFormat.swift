import Foundation

/// Localised user-facing text for the Files feature, kept pure so it can be tested.
nonisolated enum FilesText {
    /// Message for a failed files request, or `nil` when nothing should be shown (cancelled, or a login prompt opens).
    static func message(for error: any Error) -> String? {
        if error is CancellationError { return nil }
        if let urlError = error as? URLError {
            if urlError.code == .cancelled { return nil }
            return String(localized: "No connection to the bridge. Check your network and try again.")
        }
        guard let bridge = error as? BridgeError else { return error.localizedDescription }
        if bridge.requiresLogin { return nil }
        switch bridge {
        case .preconditionFailed(let code, _):
            switch code {
            case "file_in_use": return String(localized: "The printer is using this file right now, so it cannot be changed.")
            case "no_storage": return String(localized: "There is no USB storage in the printer.")
            default: return bridge.errorDescription
            }
        case .conflict: return String(localized: "A file with this name is already on the printer.")
        case .tooLarge: return String(localized: "The file is too large to upload.")
        case .notFound: return String(localized: "This file is no longer on the printer.")
        case .notConfigured: return String(localized: "No printer is set up on the bridge yet.")
        case .server(let status, _): return serverMessage(status: status) ?? bridge.errorDescription
        default: return bridge.errorDescription
        }
    }

    private static func serverMessage(status: Int) -> String? {
        switch status {
        case 400: String(localized: "This file name or request is not allowed.")
        case 408: String(localized: "The upload was too slow and was aborted.")
        case 411: String(localized: "The app could not determine the file size.")
        case 415: String(localized: "This is not a valid 3MF file.")
        case 422: String(localized: "This 3MF file is not sliced or is rejected. Slice it first and try again.")
        case 502, 504: String(localized: "The printer cannot be reached through the bridge.")
        case 503: String(localized: "The printer storage is busy. Try again shortly.")
        default: nil
        }
    }

    /// The bridge reports a job failure as raw English text; show a localised reason for the known kinds.
    static func jobError(_ raw: String?) -> String {
        let text = (raw ?? "").lowercased()
        let table: [(String, String)] = [
            ("too slow", String(localized: "The transfer to the printer was too slow.")),
            ("slow", String(localized: "The transfer to the printer was too slow.")),
            ("in use", String(localized: "The printer is using this file right now.")),
            ("storage", String(localized: "There is no usable USB storage in the printer.")),
            ("space", String(localized: "There is no space left on the storage.")),
            ("not reachable", String(localized: "The printer cannot be reached through the bridge.")),
            ("unavailable", String(localized: "The printer cannot be reached through the bridge.")),
            ("timeout", String(localized: "The printer did not respond in time.")),
        ]
        return table.first { text.contains($0.0) }?.1 ?? String(localized: "The upload to the printer failed.")
    }

    /// True when the printer has no usable storage (list shows an empty-state instead of an error).
    static func isNoStorage(_ error: any Error) -> Bool {
        if case .preconditionFailed(let code, _)? = error as? BridgeError { return code == "no_storage" }
        return false
    }

    static func isFileInUse(_ error: any Error) -> Bool {
        if case .preconditionFailed(let code, _)? = error as? BridgeError { return code == "file_in_use" }
        return false
    }
}

nonisolated enum FilesFormat {
    /// "52 min", "1 hr, 12 min" (locale-dependent); seconds below a minute round up to 1 min.
    static func duration(seconds: Int) -> String {
        guard seconds > 0 else { return "-" }
        let minutes = max(1, (seconds + 30) / 60)
        return Duration.seconds(minutes * 60).formatted(.units(allowed: [.hours, .minutes], width: .abbreviated))
    }

    static func weight(grams: Double) -> String {
        grams.formatted(.number.precision(.fractionLength(0...1))) + " g"
    }

    static func bytes(_ count: Int64) -> String {
        count.formatted(.byteCount(style: .file, allowedUnits: [.kb, .mb, .gb], spellsOutZero: false))
    }

    /// 0...1 of the whole upload: the phone-to-bridge leg is the first half, bridge-to-printer the second.
    static func overall(send: Double, transfer: Double) -> Double {
        0.5 * min(1, max(0, send)) + 0.5 * min(1, max(0, transfer))
    }

    /// Seconds to wait before meta poll `attempt` (0-based): 1, 2, 4, 8, 16, 30, 30...
    static func metaBackoff(attempt: Int) -> Int {
        min(30, 1 << min(max(attempt, 0), 5))
    }
}
