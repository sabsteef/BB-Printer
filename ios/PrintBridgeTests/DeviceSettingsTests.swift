import Foundation
import Testing
@testable import PrintBridge

@Suite @MainActor struct AMSSettingsModelTests {
    @Test func `load shows the flags from the report`() async {
        let g = FakeExtrasGateway()
        g.api.amsResult = .success(AMSSettings(startupRead: true, trayRead: false, remainCalibrate: nil))
        let m = AMSSettingsModel(gateway: g, confirmDelay: .zero)
        await m.load()
        #expect(m.phase == .loaded)
        #expect(m.value(.startupRead) == true)
        #expect(m.value(.remainCalibrate) == nil)
    }

    @Test func `a change sends all three flags with unknown as off`() async {
        let g = FakeExtrasGateway()
        g.api.amsResult = .success(AMSSettings(startupRead: true, trayRead: nil, remainCalibrate: nil))
        let m = AMSSettingsModel(gateway: g, confirmDelay: .zero)
        await m.load()
        await m.set(.remainCalibrate, to: true)
        #expect(g.api.calls.contains("ams:true:false:true"))
        #expect(m.value(.remainCalibrate) == true)
        #expect(m.value(.trayRead) == false)
    }

    @Test func `without login nothing is sent`() async {
        let g = FakeExtrasGateway()
        g.canControl = false
        let m = AMSSettingsModel(gateway: g, confirmDelay: .zero)
        await m.set(.trayRead, to: true)
        #expect(g.loginRequests == 1)
        #expect(g.api.calls.isEmpty)
    }

    @Test func `a refusal keeps the old value and explains`() async {
        let g = FakeExtrasGateway()
        g.api.amsResult = .success(AMSSettings(startupRead: false, trayRead: false, remainCalibrate: false))
        g.api.settingResult = .failure(BridgeError.preconditionFailed(code: "printer_busy", message: ""))
        let m = AMSSettingsModel(gateway: g, confirmDelay: .zero)
        await m.load()
        await m.set(.startupRead, to: true)
        #expect(m.value(.startupRead) == false)
        #expect(m.message == ExtrasText.reason("printer_busy"))
    }
}

@Suite @MainActor struct CameraSettingsModelTests {
    @Test func `decodes the bridge view with unknown values`() throws {
        let json = #"{"resolution":"","resolution_supported":["720p","1080p"],"current_camera":null,"cameras":[0,1],"timelapse":null,"record":true}"#
        let s = try JSONDecoder().decode(CameraSettings.self, from: Data(json.utf8))
        #expect(s.resolution == nil)
        #expect(s.canChooseResolution && s.canChooseCamera)
        #expect(s.timelapse == nil && s.record == true)
    }

    @Test func `one resolution or camera is not a choice`() {
        let s = CameraSettings(resolutionSupported: ["1080p"], cameras: [4])
        #expect(!s.canChooseResolution && !s.canChooseCamera)
    }

    @Test func `request carries exactly one field`() throws {
        let enc = JSONEncoder()
        #expect(String(data: try enc.encode(CameraChangeRequest(.camera(1))), encoding: .utf8) == #"{"camera_id":1}"#)
        #expect(String(data: try enc.encode(CameraChangeRequest(.timelapse(true))), encoding: .utf8) == #"{"timelapse":true}"#)
        #expect(String(data: try enc.encode(CameraChangeRequest(.resolution("720p"))), encoding: .utf8) == #"{"resolution":"720p"}"#)
    }

    @Test func `apply sends the change and updates the value`() async {
        let g = FakeExtrasGateway()
        g.api.cameraResult = .success(CameraSettings(timelapse: false))
        let m = CameraSettingsModel(gateway: g)
        await m.load()
        await m.apply(.timelapse(true))
        #expect(g.api.calls.contains("cam:timelapse(true)"))
        #expect(m.settings.timelapse == true)
    }

    @Test func `refusal keeps the value`() async {
        let g = FakeExtrasGateway()
        g.api.cameraResult = .success(CameraSettings(resolution: "1080p"))
        g.api.settingResult = .failure(BridgeError.preconditionFailed(code: "resolution_unsupported", message: ""))
        let m = CameraSettingsModel(gateway: g)
        await m.load()
        await m.apply(.resolution("720p"))
        #expect(m.settings.resolution == "1080p")
        #expect(m.message == ExtrasText.reason("resolution_unsupported"))
    }

    @Test func `without login nothing is sent`() async {
        let g = FakeExtrasGateway()
        g.canControl = false
        let m = CameraSettingsModel(gateway: g)
        await m.apply(.record(true))
        #expect(g.loginRequests == 1)
        #expect(g.api.calls.isEmpty)
    }
}

@Suite @MainActor struct SafetySettingsModelTests {
    private func loaded(_ settings: SafetySettings) async -> (SafetySettingsModel, FakeExtrasGateway) {
        let g = FakeExtrasGateway()
        g.api.safetyResult = .success(settings)
        let m = SafetySettingsModel(gateway: g, confirmDelay: .zero)
        await m.load()
        return (m, g)
    }

    @Test func `the bridge reply decodes, unknown modes stay unknown`() throws {
        let json = #"{"door":{"supported":true,"mode":"pause"},"idle_heating":{"supported":false,"enabled":null}}"#
        let s = try JSONDecoder().decode(SafetySettings.self, from: Data(json.utf8))
        #expect(s.door == SafetySettings.Door(supported: true, mode: .pause))
        #expect(s.idleHeating.supported == false)
        let odd = try JSONDecoder().decode(SafetySettings.self, from: Data(#"{"door":{"supported":true,"mode":"slow_down"},"idle_heating":{"supported":false}}"#.utf8))
        #expect(odd.door.mode == nil)
    }

    @Test func `door on and action follow the mode`() async {
        let (m, _) = await loaded(SafetySettings(door: .init(supported: true, mode: .pause)))
        #expect(m.phase == .loaded)
        #expect(m.doorOn == true)
        #expect(m.doorAction == .pause)
        let (off, _) = await loaded(SafetySettings(door: .init(supported: true, mode: .off)))
        #expect(off.doorOn == false)
        #expect(off.doorAction == .warning)
    }

    @Test func `switching the door on sends the chosen action, off sends off`() async {
        let (m, g) = await loaded(SafetySettings(door: .init(supported: true, mode: .off)))
        await m.setDoorAction(.pause)
        #expect(g.api.calls.contains("door:pause") == false)
        await m.setDoorOn(true)
        #expect(g.api.calls.contains("door:pause"))
        #expect(m.doorOn == true)
        await m.setDoorOn(false)
        #expect(g.api.calls.contains("door:off"))
        #expect(m.doorOn == false)
    }

    @Test func `changing the action while on sends it`() async {
        let (m, g) = await loaded(SafetySettings(door: .init(supported: true, mode: .warning)))
        await m.setDoorAction(.pause)
        #expect(g.api.calls.contains("door:pause"))
        #expect(m.doorAction == .pause)
    }

    @Test func `a refusal keeps the old mode and explains`() async {
        let (m, g) = await loaded(SafetySettings(door: .init(supported: true, mode: .warning)))
        g.api.settingResult = .failure(BridgeError.preconditionFailed(code: "printer_busy", message: ""))
        await m.setDoorOn(false)
        #expect(m.doorOn == true)
        #expect(m.message != nil)
    }

    @Test func `without login nothing is sent`() async {
        let (m, g) = await loaded(SafetySettings(door: .init(supported: true, mode: .warning)))
        g.canControl = false
        await m.setDoorOn(false)
        #expect(g.loginRequests == 1)
        #expect(!g.api.calls.contains("door:off"))
    }
}

/// The bridge answers once the command is on its way; the printer can still refuse it (the H2D did so live for
/// ams_user_setting with ams_id -1). Each settings page re-reads and says so when the change did not stick.
@Suite @MainActor struct SettingConfirmationTests {
    @Test func `AMS: a change the printer kept stays without a message`() async {
        let g = FakeExtrasGateway()
        g.api.amsResult = .success(AMSSettings(startupRead: true, trayRead: true, remainCalibrate: false))
        let m = AMSSettingsModel(gateway: g, confirmDelay: .zero)
        await m.load()
        g.api.amsResult = .success(AMSSettings(startupRead: true, trayRead: true, remainCalibrate: true))
        await m.set(.remainCalibrate, to: true)
        #expect(m.value(.remainCalibrate) == true)
        #expect(m.message == nil)
    }

    @Test func `AMS: a change the printer refused shows the real state and explains`() async {
        let g = FakeExtrasGateway()
        g.api.amsResult = .success(AMSSettings(startupRead: true, trayRead: true, remainCalibrate: true))
        let m = AMSSettingsModel(gateway: g, confirmDelay: .zero)
        await m.load()
        g.api.applies = false
        await m.set(.remainCalibrate, to: false)
        #expect(m.value(.remainCalibrate) == true)
        #expect(m.message == SettingConfirmation.notApplied)
    }

    @Test func `options: a refused toggle flips back and explains`() async {
        let g = FakeExtrasGateway()
        g.api.optionsResult = .success(PrinterOptions(options: [PrinterOption(key: "sound_enable", enabled: false)], calibrations: []))
        let m = PrinterOptionsModel(gateway: g, confirmDelay: .zero)
        await m.load()
        g.api.applies = false
        await m.toggle("sound_enable", to: true)
        #expect(m.options.first?.enabled == false)
        #expect(m.message == SettingConfirmation.notApplied)
    }

    @Test func `safety: a refused door mode flips back and explains`() async {
        let g = FakeExtrasGateway()
        g.api.safetyResult = .success(SafetySettings(door: .init(supported: true, mode: .warning)))
        let m = SafetySettingsModel(gateway: g, confirmDelay: .zero)
        await m.load()
        g.api.applies = false
        await m.setDoorOn(false)
        #expect(m.doorOn == true)
        #expect(m.message == SettingConfirmation.notApplied)
    }

    @Test func `a failed re-read keeps the sent value quietly`() async {
        let g = FakeExtrasGateway()
        g.api.safetyResult = .success(SafetySettings(door: .init(supported: true, mode: .warning)))
        let m = SafetySettingsModel(gateway: g, confirmDelay: .zero)
        await m.load()
        g.api.safetyResult = .failure(URLError(.timedOut))
        await m.setDoorOn(false)
        #expect(m.doorOn == false)
        #expect(m.message == nil)
    }
}
