import Foundation
import Observation

/// AMS settings page: the three read/calibration switches. Sent only as a set (see `AMSSettingsRequest`).
@Observable
final class AMSSettingsModel {
    enum Flag: Sendable { case startupRead, trayRead, remainCalibrate }

    private(set) var phase: PrinterOptionsModel.Phase = .loading
    private(set) var settings = AMSSettings()
    private(set) var isSending = false
    var message: String?

    let gateway: any ExtrasGateway
    private let confirmDelay: Duration

    init(gateway: any ExtrasGateway, confirmDelay: Duration = SettingConfirmation.delay) {
        self.gateway = gateway
        self.confirmDelay = confirmDelay
    }

    func load() async {
        do {
            settings = try await gateway.call { try await $0.amsSettings() }
            phase = .loaded
        } catch {
            if let text = ExtrasText.message(for: error) { phase = .failed(text) }
        }
    }

    func value(_ flag: Flag) -> Bool? {
        switch flag {
        case .startupRead: settings.startupRead
        case .trayRead: settings.trayRead
        case .remainCalibrate: settings.remainCalibrate
        }
    }

    /// A flag the report does not show counts as off in the set that is sent.
    func set(_ flag: Flag, to on: Bool) async {
        guard gateway.canControl else { return gateway.requestLogin() }
        guard !isSending else { return }
        var next = settings
        switch flag {
        case .startupRead: next.startupRead = on
        case .trayRead: next.trayRead = on
        case .remainCalibrate: next.remainCalibrate = on
        }
        let request = AMSSettingsRequest(startupRead: next.startupRead ?? false, trayRead: next.trayRead ?? false,
                                         remainCalibrate: next.remainCalibrate ?? false)
        isSending = true
        defer { isSending = false }
        do {
            try await gateway.call { try await $0.setAMSSettings(request) }
            let sent = AMSSettings(startupRead: request.startupRead, trayRead: request.trayRead, remainCalibrate: request.remainCalibrate)
            settings = sent
            let gateway = gateway
            if let fresh = await SettingConfirmation.reread(after: confirmDelay, { try await gateway.call { try await $0.amsSettings() } }) {
                settings = fresh
                if fresh != sent { message = SettingConfirmation.notApplied }
            }
        } catch {
            message = ExtrasText.message(for: error)
        }
    }
}

/// Camera part of the liveview settings: resolution, camera, timelapse and recording.
@Observable
final class CameraSettingsModel {
    private(set) var phase: PrinterOptionsModel.Phase = .loading
    private(set) var settings = CameraSettings()
    private(set) var isSending = false
    var message: String?

    let gateway: any ExtrasGateway

    init(gateway: any ExtrasGateway) { self.gateway = gateway }

    func load() async {
        do {
            settings = try await gateway.call { try await $0.cameraSettings() }
            phase = .loaded
        } catch {
            if let text = ExtrasText.message(for: error) { phase = .failed(text) }
        }
    }

    func apply(_ change: CameraChange) async {
        guard gateway.canControl else { return gateway.requestLogin() }
        guard !isSending else { return }
        isSending = true
        defer { isSending = false }
        do {
            try await gateway.call { try await $0.changeCamera(change) }
            switch change {
            case .resolution(let value): settings.resolution = value
            case .camera(let value): settings.currentCamera = value
            case .timelapse(let value): settings.timelapse = value
            case .record(let value): settings.record = value
            }
        } catch {
            message = ExtrasText.message(for: error)
        }
    }
}
