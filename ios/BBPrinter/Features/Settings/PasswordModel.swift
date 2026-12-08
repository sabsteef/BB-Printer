import Foundation
import Observation

/// Form state for changing the bridge password of the logged-in account.
@Observable
final class PasswordModel {
    static let minLength = 12

    var current = ""
    var new = ""
    var confirm = ""
    var revokeOthers = false
    private(set) var isBusy = false
    private(set) var message: (text: String, isError: Bool)?
    private let session: BridgeSession

    init(session: BridgeSession) { self.session = session }

    var problem: String? {
        if new.count < Self.minLength { return String(localized: "The new password needs at least \(Self.minLength) characters.") }
        if new != confirm { return String(localized: "The two new passwords do not match.") }
        if new == current { return String(localized: "Choose a password that differs from the current one.") }
        return nil
    }

    var canSubmit: Bool { session.isTrusted && !isBusy && !current.isEmpty && problem == nil }
    var loginHint: String? { session.isTrusted ? nil : String(localized: "Sign in to change your password.") }

    func submit() async {
        guard canSubmit else { return }
        isBusy = true
        defer { isBusy = false }
        do {
            let (oldPassword, newPassword, others) = (current, new, revokeOthers)
            try await session.call { try await $0.changePassword(current: oldPassword, new: newPassword, revokeOtherDevices: others) }
            current = ""; new = ""; confirm = ""
            message = (others ? String(localized: "Password changed. Other devices have been signed out.") : String(localized: "Password changed."), false)
        } catch BridgeError.invalidCredentials {
            message = (String(localized: "The current password is incorrect."), true)
        } catch {
            if (error as? BridgeError)?.requiresLogin != true { message = (error.localizedDescription, true) }
        }
    }
}
