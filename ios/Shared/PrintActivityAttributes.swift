import ActivityKit
import Foundation

/// Live Activity payload shared by the app and the widget extension. The bridge pushes the
/// content state as JSON (snake_case keys), so the keys here are the wire contract
/// (notes/architecture/2026-11-30-live-activity-push.md).
nonisolated struct PrintActivityAttributes: ActivityAttributes {
    nonisolated struct ContentState: Codable, Hashable, Sendable {
        enum Phase: String, Codable, Hashable, Sendable {
            case printing, paused, preparing, finished, failed, error

            /// An unknown value from a newer bridge must not drop the whole update.
            init(from decoder: any Decoder) throws {
                let raw = try decoder.singleValueContainer().decode(String.self)
                self = Phase(rawValue: raw) ?? .error
            }

            var isTerminal: Bool { self == .finished || self == .failed }
        }

        enum Nozzle: String, Codable, Hashable, Sendable { case left, right }

        enum HMSLevel: String, Codable, Hashable, Sendable {
            case none, warning, error

            init(from decoder: any Decoder) throws {
                let raw = try decoder.singleValueContainer().decode(String.self)
                self = HMSLevel(rawValue: raw) ?? .warning
            }
        }

        var state: Phase
        /// 0...100
        var progress: Int
        var remainingMinutes: Int
        var layer: Int
        var totalLayers: Int
        /// Unix seconds: now + remaining at the time of the snapshot.
        var endsAt: Double
        var stage: String?
        var activeNozzle: Nozzle?
        var hmsSeverity: HMSLevel

        enum CodingKeys: String, CodingKey {
            case state, progress, layer, stage
            case remainingMinutes = "remaining_min"
            case totalLayers = "total_layers"
            case endsAt = "ends_at"
            case activeNozzle = "active_nozzle"
            case hmsSeverity = "hms_severity"
        }

        init(state: Phase, progress: Int, remainingMinutes: Int, layer: Int, totalLayers: Int, endsAt: Double,
             stage: String? = nil, activeNozzle: Nozzle? = nil, hmsSeverity: HMSLevel = .none) {
            self.state = state
            self.progress = progress
            self.remainingMinutes = remainingMinutes
            self.layer = layer
            self.totalLayers = totalLayers
            self.endsAt = endsAt
            self.stage = stage
            self.activeNozzle = activeNozzle
            self.hmsSeverity = hmsSeverity
        }

        /// Tolerant of missing optional fields, so a lean push still decodes.
        init(from decoder: any Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            state = try c.decode(Phase.self, forKey: .state)
            progress = min(100, max(0, try c.decodeIfPresent(Int.self, forKey: .progress) ?? 0))
            remainingMinutes = max(0, try c.decodeIfPresent(Int.self, forKey: .remainingMinutes) ?? 0)
            layer = try c.decodeIfPresent(Int.self, forKey: .layer) ?? 0
            totalLayers = try c.decodeIfPresent(Int.self, forKey: .totalLayers) ?? 0
            endsAt = try c.decodeIfPresent(Double.self, forKey: .endsAt) ?? 0
            stage = try c.decodeIfPresent(String.self, forKey: .stage)
            activeNozzle = try? c.decodeIfPresent(Nozzle.self, forKey: .activeNozzle)
            hmsSeverity = try c.decodeIfPresent(HMSLevel.self, forKey: .hmsSeverity) ?? .none
        }

        var endDate: Date { Date(timeIntervalSince1970: endsAt) }

        /// Start of the progress timer: derived from percent and remaining time, so the bar keeps
        /// moving between pushes. Nil when the job has no usable timing.
        var timerRange: ClosedRange<Date>? {
            guard state == .printing, remainingMinutes > 0, progress < 100, endsAt > 0 else { return nil }
            let totalSeconds = Double(remainingMinutes) * 60 / (1 - Double(progress) / 100)
            let start = endDate.addingTimeInterval(-totalSeconds)
            return start...endDate
        }

        /// True when `other` differs in more than the end time drifting by under a minute.
        func differsMeaningfully(from other: ContentState) -> Bool {
            var a = self, b = other
            let drift = abs(a.endsAt - b.endsAt)
            a.endsAt = 0
            b.endsAt = 0
            return a != b || drift >= 60
        }
    }

    var printerName: String
    var jobName: String

    enum CodingKeys: String, CodingKey {
        case printerName = "printer_name"
        case jobName = "job_name"
    }
}
