import Foundation

/// Pure text and matching for the print history.
nonisolated enum HistoryRules {
    static func resultTitle(_ result: HistoryEntry.Result) -> String {
        switch result {
        case .success: String(localized: "Succeeded")
        case .failed: String(localized: "Failed")
        case .stopped: String(localized: "Stopped")
        case .unknown: String(localized: "Unknown")
        }
    }

    static func role(_ result: HistoryEntry.Result) -> StatusRole {
        switch result {
        case .success: .success
        case .failed: .error
        case .stopped: .warning
        case .unknown: .info
        }
    }

    static func symbol(_ result: HistoryEntry.Result) -> String {
        switch result {
        case .success: "checkmark.circle"
        case .failed: "xmark.octagon"
        case .stopped: "stop.circle"
        case .unknown: "questionmark.circle"
        }
    }

    /// The name a job gets on the printer: the file name without ".gcode.3mf" or ".3mf", lower case.
    static func jobStem(_ fileName: String) -> String {
        var name = fileName.lowercased()
        for suffix in [".3mf", ".gcode"] where name.hasSuffix(suffix) { name.removeLast(suffix.count) }
        for suffix in [".3mf", ".gcode"] where name.hasSuffix(suffix) { name.removeLast(suffix.count) }
        return name
    }

    /// The model file a job was printed from, if it still exists. The printer reports the job name, so compare stems.
    static func matchingFile(for entry: HistoryEntry, in files: [PrinterFile]) -> PrinterFile? {
        let wanted = jobStem(entry.file)
        guard !wanted.isEmpty else { return nil }
        return files.first { $0.isModel && jobStem($0.name) == wanted }
    }

    static func spokenSummary(_ entry: HistoryEntry) -> String {
        var parts = [entry.file, resultTitle(entry.result)]
        if entry.durationSeconds > 0 { parts.append(FilesFormat.duration(seconds: entry.durationSeconds)) }
        if let date = entry.endedAt { parts.append(date.formatted(.dateTime.day().month(.wide).hour().minute())) }
        return parts.joined(separator: ", ")
    }

    enum DateRange: String, CaseIterable, Identifiable, Sendable {
        case all, week, month
        var id: String { rawValue }
        var title: String {
            switch self {
            case .all: String(localized: "All dates")
            case .week: String(localized: "Last 7 days")
            case .month: String(localized: "Last 30 days")
            }
        }
        var days: Int? { self == .week ? 7 : (self == .month ? 30 : nil) }
    }

    /// Entries matching the chosen result and date range. A nil result keeps every result; an entry
    /// without a date only matches "All dates".
    static func filter(_ entries: [HistoryEntry], result: HistoryEntry.Result?, range: DateRange, now: Date = .now) -> [HistoryEntry] {
        entries.filter { entry in
            if let result, entry.result != result { return false }
            guard let days = range.days else { return true }
            guard let date = entry.endedAt ?? entry.startedAt,
                  let from = Calendar.current.date(byAdding: .day, value: -days, to: now) else { return false }
            return date >= from
        }
    }

    /// "Plate 1 (30-11-2026 15:01)" under the title.
    static func plateLine(_ entry: HistoryEntry) -> String {
        guard let date = entry.endedAt ?? entry.startedAt else { return String(localized: "Plate \(entry.plate)") }
        return String(localized: "Plate \(entry.plate) (\(date.formatted(.dateTime.day().month(.twoDigits).year().hour().minute())))")
    }
}
