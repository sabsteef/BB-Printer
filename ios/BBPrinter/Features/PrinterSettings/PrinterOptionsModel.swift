import Foundation
import Observation

@Observable
final class PrinterOptionsModel {
    enum Phase: Equatable {
        case loading
        case loaded
        case failed(String)
    }

    private(set) var phase: Phase = .loading
    private(set) var options: [PrinterOption] = []
    private(set) var calibrations: [String] = []
    /// The option being sent; its switch is disabled meanwhile.
    private(set) var pendingKey: String?
    private(set) var calibrationSent = false
    var message: String?

    let gateway: any ExtrasGateway
    private let confirmDelay: Duration

    init(gateway: any ExtrasGateway, confirmDelay: Duration = SettingConfirmation.delay) {
        self.gateway = gateway
        self.confirmDelay = confirmDelay
    }

    /// Only options with a Dutch text are shown; a key from a newer bridge stays hidden.
    var visibleOptions: [PrinterOption] { options.filter { PrinterOptionText.entry(for: $0.key) != nil } }
    var visibleCalibrations: [String] { calibrations.filter { PrinterOptionText.calibrationTitle($0) != nil } }

    func load() async {
        do {
            let loaded = try await gateway.call { try await $0.options() }
            options = loaded.options
            calibrations = loaded.calibrations
            phase = .loaded
        } catch {
            if let text = ExtrasText.message(for: error) { phase = .failed(text) }
        }
    }

    func toggle(_ key: String, to enabled: Bool) async {
        guard gateway.canControl else { return gateway.requestLogin() }
        guard pendingKey == nil else { return }
        pendingKey = key
        defer { pendingKey = nil }
        do {
            try await gateway.call { try await $0.setOption(key, enabled: enabled) }
            options = options.map { $0.key == key ? PrinterOption(key: key, enabled: enabled) : $0 }
            let gateway = gateway
            if let fresh = await SettingConfirmation.reread(after: confirmDelay, { try await gateway.call { try await $0.options() } }) {
                options = fresh.options
                if fresh.options.first(where: { $0.key == key })?.enabled != enabled { message = SettingConfirmation.notApplied }
            }
        } catch {
            message = ExtrasText.message(for: error)
        }
    }

    /// Returns true when the printer accepted the calibration.
    @discardableResult
    func calibrate(_ kind: String) async -> Bool {
        guard gateway.canControl else {
            gateway.requestLogin()
            return false
        }
        do {
            try await gateway.call { try await $0.startCalibration(kind) }
            calibrationSent = true
            return true
        } catch {
            message = ExtrasText.message(for: error)
            return false
        }
    }
}
