import Foundation
import Observation

/// "Safety options": the door check (off, warning or pause). Idle heating protection is only read: the bridge
/// cannot change it yet and the H2D does not offer it.
@Observable
final class SafetySettingsModel {
    private(set) var phase: PrinterOptionsModel.Phase = .loading
    private(set) var settings = SafetySettings()
    private(set) var isSending = false
    /// The action used when the door check is switched on; follows the printer while it is on.
    private(set) var doorAction = DoorMode.warning
    var message: String?

    let gateway: any ExtrasGateway
    private let confirmDelay: Duration

    init(gateway: any ExtrasGateway, confirmDelay: Duration = SettingConfirmation.delay) {
        self.gateway = gateway
        self.confirmDelay = confirmDelay
    }

    /// nil while the printer does not report the door check.
    var doorOn: Bool? { settings.door.mode.map { $0 != .off } }

    func load() async {
        do {
            settings = try await gateway.call { try await $0.safetySettings() }
            if let mode = settings.door.mode, mode != .off { doorAction = mode }
            phase = .loaded
        } catch {
            if let text = ExtrasText.message(for: error) { phase = .failed(text) }
        }
    }

    func setDoorOn(_ on: Bool) async {
        await send(on ? doorAction : .off)
    }

    /// While the check is off this only picks the action for when it is switched on.
    func setDoorAction(_ action: DoorMode) async {
        guard action != .off else { return }
        guard doorOn == true else {
            doorAction = action
            return
        }
        await send(action)
    }

    private func send(_ mode: DoorMode) async {
        guard gateway.canControl else { return gateway.requestLogin() }
        guard !isSending else { return }
        isSending = true
        defer { isSending = false }
        do {
            try await gateway.call { try await $0.setDoorMode(mode) }
            settings.door.mode = mode
            if mode != .off { doorAction = mode }
            let gateway = gateway
            if let fresh = await SettingConfirmation.reread(after: confirmDelay, { try await gateway.call { try await $0.safetySettings() } }) {
                settings = fresh
                if fresh.door.mode != mode { message = SettingConfirmation.notApplied }
            }
        } catch {
            message = ExtrasText.message(for: error)
        }
    }
}
