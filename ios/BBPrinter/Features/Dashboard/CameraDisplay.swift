import Foundation

/// What the camera card shows. Decided from facts, never from a single player flag.
nonisolated enum CameraDisplay: Equatable, Sendable {
    case live, loading, stillOnly, unavailable

    /// Live while frames keep arriving: the last one is at most `maxAge` old.
    static func isLive(lastFrameAge: Duration?, maxAge: Duration = .seconds(3)) -> Bool {
        guard let lastFrameAge else { return false }
        return lastFrameAge <= maxAge
    }

    static func decide(isLive: Bool, streamFailed: Bool, snapshotUnavailable: Bool, hasStill: Bool) -> CameraDisplay {
        if isLive { return .live }
        if snapshotUnavailable { return .unavailable }
        if streamFailed { return hasStill ? .stillOnly : .unavailable }
        return .loading
    }

    /// The bridge answers 404 (or 503) when the printer has no camera or it is switched off.
    static func isUnavailable(_ error: any Error) -> Bool {
        switch error as? BridgeError {
        case .notFound: true
        case .server(let status, _): status == 503
        default: false
        }
    }

    var label: String {
        switch self {
        case .live: String(localized: "LIVE")
        case .loading: String(localized: "Loading")
        case .stillOnly: String(localized: "Still image")
        case .unavailable: String(localized: "Camera unavailable")
        }
    }

    var symbol: String {
        switch self {
        case .live: "dot.radiowaves.left.and.right"
        case .unavailable: "video.slash"
        case .loading, .stillOnly: "camera"
        }
    }
}
