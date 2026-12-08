import Foundation
import Observation

/// Form state for the printer connection. Saving needs a successful test of exactly the values in
/// the form; a certificate the bridge has not pinned yet (new host, or a changed one) must be
/// confirmed by the user first, because the access code is only sent over a pinned connection.
@Observable
final class PrinterSettingsModel {
    struct Inputs: Equatable {
        var host: String
        var serial: String
        var accessCode: String
    }

    struct PendingCertificate: Equatable {
        let fingerprint: String
        let state: PinState
    }

    var host = ""
    var serial = ""
    var accessCode = ""
    private(set) var configured = false
    private(set) var accessCodeSet = false
    private(set) var isBusy = false
    private(set) var message: (text: String, isError: Bool)?
    /// Set while the user must confirm a new or changed certificate.
    private(set) var pending: PendingCertificate?
    /// Host the bridge stored its access code for. The code is never reused for another host.
    private var storedHost = ""
    private var tested: (inputs: Inputs, fingerprint: String)?
    private let session: BridgeSession

    init(session: BridgeSession) { self.session = session }

    var inputs: Inputs {
        Inputs(host: host.trimmingCharacters(in: .whitespaces), serial: serial.trimmingCharacters(in: .whitespaces),
               accessCode: accessCode)
    }

    /// True when leaving the code empty keeps the stored one: only for the host it was entered for.
    var keepsStoredCode: Bool { accessCodeSet && inputs.host.lowercased() == storedHost.lowercased() }
    var isValid: Bool { Self.validationProblem(inputs, codeStored: keepsStoredCode) == nil }
    var canTest: Bool { session.isTrusted && !isBusy && isValid && pending == nil }
    var canSave: Bool { session.isTrusted && !isBusy && tested?.inputs == inputs }
    var isTested: Bool { tested?.inputs == inputs }
    var loginHint: String? { session.isTrusted ? nil : String(localized: "Sign in to change the printer connection.") }

    static func validationProblem(_ inputs: Inputs, codeStored: Bool) -> String? {
        if inputs.host.isEmpty { return String(localized: "Enter the IP address of the printer.") }
        if inputs.serial.count < 8 || !inputs.serial.allSatisfy({ $0.isASCII && ($0.isLetter || $0.isNumber) }) {
            return String(localized: "The serial number is at least 8 letters or digits.")
        }
        if inputs.accessCode.isEmpty { return codeStored ? nil : String(localized: "Enter the access code. For a different IP address the stored code is not reused.") }
        if inputs.accessCode.count != 8 || !inputs.accessCode.allSatisfy({ $0.isASCII && ($0.isLetter || $0.isNumber) }) {
            return String(localized: "The access code is 8 letters or digits.")
        }
        return nil
    }

    /// "AB:CD:..." in two lines of 16 bytes, easy to compare with the printer or Bambu Studio.
    static func formatted(fingerprint: String) -> String {
        let bytes = stride(from: 0, to: fingerprint.count, by: 2).map { index -> String in
            let start = fingerprint.index(fingerprint.startIndex, offsetBy: index)
            let end = fingerprint.index(start, offsetBy: min(2, fingerprint.distance(from: start, to: fingerprint.endIndex)))
            return fingerprint[start..<end].uppercased()
        }
        return stride(from: 0, to: bytes.count, by: 16).map { bytes[$0..<min($0 + 16, bytes.count)].joined(separator: ":") }
            .joined(separator: "\n")
    }

    func load() async {
        guard let settings = try? await session.client.printer() else { return }
        configured = settings.configured
        accessCodeSet = settings.accessCodeSet ?? settings.configured
        host = settings.host ?? ""
        storedHost = settings.host ?? ""
        serial = settings.serial ?? ""
    }

    func testConnection() async {
        if let problem = Self.validationProblem(inputs, codeStored: keepsStoredCode) { return fail(text: problem) }
        let snapshot = inputs
        message = nil
        pending = nil
        tested = nil
        await run {
            let peer = try await self.session.call {
                try await $0.checkPrinter(host: snapshot.host, serial: snapshot.serial, accessCode: "", fingerprint: nil)
            }
            if peer.pinState == .match {
                try await self.verifyCode(snapshot, fingerprint: peer.fingerprint)
            } else {
                self.pending = PendingCertificate(fingerprint: peer.fingerprint, state: peer.pinState)
            }
        }
    }

    /// The user compared the fingerprint and accepts it.
    func confirmCertificate() async {
        guard let pending else { return }
        let snapshot = inputs
        await run {
            try await self.verifyCode(snapshot, fingerprint: pending.fingerprint)
            self.pending = nil
        }
    }

    func rejectCertificate() {
        pending = nil
        message = (String(localized: "Not trusted. Nothing was saved."), true)
    }

    func save() async {
        guard let tested, tested.inputs == inputs else { return fail(text: String(localized: "Test the connection first.")) }
        await run {
            try await self.session.call {
                try await $0.setPrinter(host: tested.inputs.host, serial: tested.inputs.serial,
                                        accessCode: tested.inputs.accessCode, pinSHA256: tested.fingerprint)
            }
            self.accessCode = ""
            self.configured = true
            self.storedHost = tested.inputs.host
            self.accessCodeSet = true
            self.tested = nil
            self.message = (String(localized: "Saved. The bridge is reconnecting to the printer."), false)
        }
    }

    private func verifyCode(_ snapshot: Inputs, fingerprint: String) async throws {
        _ = try await session.call {
            try await $0.checkPrinter(host: snapshot.host, serial: snapshot.serial, accessCode: snapshot.accessCode,
                                      fingerprint: fingerprint)
        }
        tested = (snapshot, fingerprint)
        message = (String(localized: "Connection works. You can save now."), false)
    }

    private func run(_ work: () async throws -> Void) async {
        isBusy = true
        defer { isBusy = false }
        do {
            try await work()
        } catch {
            pending = nil
            // A rejected device token opens the login sheet instead of an inline error.
            if (error as? BridgeError)?.requiresLogin != true { message = (error.localizedDescription, true) }
        }
    }

    private func fail(text: String) { message = (text, true) }
}
