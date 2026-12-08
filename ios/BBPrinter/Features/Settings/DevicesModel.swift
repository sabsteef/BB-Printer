import Foundation
import Observation

/// The devices the bridge trusts. Revoking another device goes through the API; revoking this one
/// is a normal logout, which also clears the local token.
@Observable
final class DevicesModel {
    private(set) var devices: [BridgeDevice] = []
    private(set) var isBusy = false
    private(set) var message: (text: String, isError: Bool)?
    private let session: BridgeSession

    init(session: BridgeSession) { self.session = session }

    var isTrusted: Bool { session.isTrusted }

    func load() async {
        guard session.isTrusted else { return }
        await run { self.devices = try await self.session.call { try await $0.devices() } }
    }

    func revoke(_ device: BridgeDevice) async {
        if device.current {
            isBusy = true
            let note = await session.logout()
            isBusy = false
            devices = []
            message = (note ?? String(localized: "This device was signed out."), note != nil)
            return
        }
        await run {
            try await self.session.call { try await $0.revokeDevice(id: device.id) }
            self.devices.removeAll { $0.id == device.id }
            self.message = (String(localized: "\(device.name) was revoked."), false)
        }
    }

    static func confirmationText(for device: BridgeDevice) -> String {
        device.current
            ? String(localized: "You will be signed out on this device. You can still view, but need to sign in again to control.")
            : String(localized: "\(device.name) can no longer control the printer until it signs in again.")
    }

    private func run(_ work: () async throws -> Void) async {
        isBusy = true
        defer { isBusy = false }
        do {
            try await work()
        } catch {
            if (error as? BridgeError)?.requiresLogin != true { message = (error.localizedDescription, true) }
        }
    }
}
