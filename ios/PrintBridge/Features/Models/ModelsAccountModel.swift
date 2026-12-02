import Foundation
import Observation

/// Signing in to MakerWorld through the bridge, or pasting a token when a captcha blocks the login.
/// The password lives only in this model while the sheet is open and goes to the bridge once.
@Observable
final class ModelsAccountModel {
    enum Step: Equatable { case credentials, emailCode, authenticatorCode, captcha }

    let gateway: any ModelsGateway
    var account = ""
    var password = ""
    var code = ""
    var pastedToken = ""
    private(set) var step: Step = .credentials
    private(set) var tokenSet: Bool?
    private(set) var isBusy = false
    private(set) var message: (text: String, isError: Bool)?

    init(gateway: any ModelsGateway) { self.gateway = gateway }

    var canSubmit: Bool {
        guard !isBusy, gateway.canControl else { return false }
        switch step {
        case .credentials: return !account.trimmed.isEmpty && !password.isEmpty
        case .emailCode, .authenticatorCode: return !code.trimmed.isEmpty && (step == .authenticatorCode || !password.isEmpty)
        case .captcha: return false
        }
    }

    var statusText: String { tokenSet.map { $0 ? String(localized: "Signed in") : String(localized: "Not signed in") } ?? String(localized: "Unknown") }

    func loadStatus() async {
        tokenSet = try? await gateway.call { try await $0.makerWorldSettings() }.tokenSet
    }

    func submit() async {
        guard gateway.canControl else {
            gateway.requestLogin()
            return
        }
        isBusy = true
        message = nil
        defer { isBusy = false }
        let sentCode = step == .credentials ? nil : code.trimmed
        let (account, password) = (account.trimmed, password)
        do {
            let result = try await gateway.call { try await $0.makerWorldLogin(account: account, password: password, code: sentCode) }
            apply(result)
        } catch {
            handle(error)
        }
    }

    private func apply(_ result: MakerWorldLoginResult) {
        code = ""
        switch result.status {
        case .ok:
            password = ""
            step = .credentials
            tokenSet = true
            message = (String(localized: "You are signed in to MakerWorld."), false)
        case .codeRequired:
            step = .emailCode
            message = (String(localized: "MakerWorld sent a code to your email. Enter it below."), false)
        case .tfaRequired:
            step = .authenticatorCode
            message = (String(localized: "Enter the code from your authenticator app."), false)
        case .captchaRequired:
            password = ""
            step = .captcha
            message = (String(localized: "MakerWorld asks for a check the bridge cannot do. Paste an access token below."), true)
        case .unknown:
            message = (String(localized: "Unexpected response from the bridge."), true)
        }
    }

    private func handle(_ error: any Error) {
        if (error as? BridgeError)?.requiresLogin == true { gateway.requestLogin() }
        if case BridgeError.invalidCredentials = error {
            // The code may be wrong or expired: start again from the e-mail and password.
            step = .credentials
            code = ""
            message = (String(localized: "Email, password or code is incorrect."), true)
        } else {
            message = (ModelsText.message(for: error), true)
        }
    }

    func savePastedToken() async {
        isBusy = true
        message = nil
        defer { isBusy = false }
        let token = pastedToken.trimmed
        do {
            let result = try await gateway.call { try await $0.setMakerWorldToken(token) }
            tokenSet = result.tokenSet
            pastedToken = ""
            if result.tokenSet { step = .credentials }
            message = (result.tokenSet ? String(localized: "Token saved.") : String(localized: "Token removed."), false)
        } catch {
            message = (MakerWorldImportModel.message(for: error), true)
        }
    }

    func logout() async {
        isBusy = true
        message = nil
        defer { isBusy = false }
        do {
            tokenSet = try await gateway.call { try await $0.makerWorldLogout() }.tokenSet
            message = (String(localized: "Signed out of MakerWorld."), false)
        } catch {
            message = (ModelsText.message(for: error), true)
        }
    }

    func showTokenPaste() { step = .captcha }
    func backToLogin() { step = .credentials; code = ""; message = nil }

    /// Wipes secrets when the sheet closes.
    func clearSecrets() {
        password = ""
        code = ""
        pastedToken = ""
    }
}

private extension String {
    var trimmed: String { trimmingCharacters(in: .whitespacesAndNewlines) }
}
