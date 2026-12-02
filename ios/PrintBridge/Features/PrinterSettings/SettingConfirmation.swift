import Foundation

/// The bridge answers as soon as a settings command is on its way; the printer can still refuse it without the app
/// hearing about it. Settings pages wait this long (Bambu Studio holds a sent value for 3 s) and read the state
/// again: a value that did not stick is shown as it really is, with `notApplied`.
nonisolated enum SettingConfirmation {
    static let delay: Duration = .seconds(4)

    static var notApplied: String {
        String(localized: "The printer did not take over the change. The switch shows its current state.")
    }

    /// Waits, then returns the fresh state, or nil when it could not be read (the sent value is kept then).
    static func reread<T: Sendable>(after delay: Duration, _ read: () async throws -> T) async -> T? {
        if delay > .zero { try? await Task.sleep(for: delay) }
        return try? await read()
    }
}
