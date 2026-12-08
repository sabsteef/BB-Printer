import Foundation
import LocalAuthentication
import Observation
import UIKit
import UniformTypeIdentifiers

/// Hands the pairing code to another device. The code holds the keys of the bridge, so it takes a login the bridge
/// still accepts plus Face ID or the passcode, is never shown on screen and expires on the clipboard.
@Observable
final class PairDeviceModel {
    nonisolated static let clipboardMinutes = 2

    private(set) var isBusy = false
    private(set) var message: (text: String, isError: Bool)?
    private let session: BridgeSession
    private let authenticate: @MainActor () async throws -> Void
    private let copy: @MainActor (String) -> Void

    init(session: BridgeSession,
         authenticate: @escaping @MainActor () async throws -> Void = DeviceOwnerCheck.run,
         copy: @escaping @MainActor (String) -> Void = PairDeviceModel.copyToClipboard) {
        self.session = session
        self.authenticate = authenticate
        self.copy = copy
    }

    var isTrusted: Bool { session.isTrusted }

    func copyCode() async {
        guard session.isTrusted, !isBusy else { return }
        isBusy = true
        message = nil
        defer { isBusy = false }
        do {
            try await session.refresh() // a device revoked on the bridge loses its login here
            guard session.isTrusted else { return }
            try await authenticate()
            try await session.refresh() // it may have been revoked while the prompt was open
            guard session.isTrusted else { return }
            copy(session.config.pairingCode())
            message = (String(localized: "Copied. The code is removed from this device's clipboard after 2 minutes. Copies pasted or saved elsewhere remain."), false)
        } catch DeviceOwnerCheck.Failure.cancelled {
            // The user changed their mind.
        } catch {
            message = (error.localizedDescription, true)
        }
    }

    private static func copyToClipboard(_ code: String) {
        UIPasteboard.general.setItems([[UTType.utf8PlainText.identifier: code]],
                                      options: [.expirationDate: Date.now.addingTimeInterval(Double(clipboardMinutes) * 60)])
    }
}

/// Face ID, Touch ID or the passcode of this device.
enum DeviceOwnerCheck {
    enum Failure: LocalizedError, Equatable {
        case cancelled, unavailable, failed

        var errorDescription: String? {
            switch self {
            case .cancelled: nil
            case .unavailable: String(localized: "Set a passcode on this device first. Without it the pairing code cannot be protected.")
            case .failed: String(localized: "This device could not confirm that it is you. The code was not copied.")
            }
        }
    }

    static func run() async throws {
        let context = LAContext()
        guard context.canEvaluatePolicy(.deviceOwnerAuthentication, error: nil) else { throw Failure.unavailable }
        do {
            guard try await context.evaluatePolicy(.deviceOwnerAuthentication,
                                                   localizedReason: String(localized: "Confirm that you want to copy the pairing code.")) else { throw Failure.failed }
        } catch let error as LAError {
            switch error.code {
            case .userCancel, .systemCancel, .appCancel: throw Failure.cancelled
            case .passcodeNotSet: throw Failure.unavailable
            default: throw Failure.failed
            }
        }
    }
}
