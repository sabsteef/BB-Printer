import Foundation
import SwiftUI
import Testing
import UIKit
@testable import PrintBridge

@Suite struct LaneBRulesTests {
    private static func entry(_ id: String, _ result: HistoryEntry.Result, daysAgo: Int?) -> HistoryEntry {
        let date = daysAgo.flatMap { Calendar.current.date(byAdding: .day, value: -$0, to: .now) }
        return HistoryEntry(id: id, file: id, endedAt: date, result: result)
    }

    @Test func `history filter combines result and date range`() {
        let all = [Self.entry("a", .success, daysAgo: 1), Self.entry("b", .failed, daysAgo: 3),
                   Self.entry("c", .success, daysAgo: 20), Self.entry("d", .success, daysAgo: nil)]
        #expect(HistoryRules.filter(all, result: nil, range: .all).count == 4)
        #expect(HistoryRules.filter(all, result: .success, range: .all).map(\.id) == ["a", "c", "d"])
        #expect(HistoryRules.filter(all, result: nil, range: .week).map(\.id) == ["a", "b"])
        #expect(HistoryRules.filter(all, result: .success, range: .month).map(\.id) == ["a", "c"])
    }

    @Test func `plate line shows plate and date`() {
        #expect(HistoryRules.plateLine(HistoryEntry(id: "x", file: "x", plate: 2)) == "Plate 2")
        #expect(HistoryRules.plateLine(Self.entry("x", .success, daysAgo: 0)).hasPrefix("Plate 1 ("))
    }

    @Test func `device name is trimmed capped and never empty`() {
        #expect(DeviceName.sanitized("  Werkplaats  ") == "Werkplaats")
        #expect(DeviceName.sanitized("   ") == nil)
        #expect(DeviceName.sanitized(String(repeating: "x", count: 99))?.count == DeviceName.maxLength)
    }

    @Test func `serial is masked except the last four`() {
        #expect(FirmwareText.maskedSerial("ABCDEFGH1234") == "••••••••1234")
        #expect(FirmwareText.maskedSerial("AB") == "••")
    }

    @Test func `choosing a calibration replaces the previous choice`() {
        #expect(CalibrationAvailability.choose("vibration", current: "bed_leveling", on: true) == "vibration")
        #expect(CalibrationAvailability.choose("vibration", current: "vibration", on: false) == nil)
        #expect(CalibrationAvailability.choose("bed_leveling", current: "vibration", on: false) == "vibration")
    }

    @Test func `liveview autoplay keys are stable`() {
        #expect(LiveviewAutoplay.allCases.map(\.rawValue) == ["any", "wifi", "off"])
        #expect(LiveviewAutoplay.storageKey == "liveviewAutoplay")
    }

    @Test func `detection options are split from general ones`() {
        #expect(PrinterOptionText.detectionKeys.allSatisfy { PrinterOptionText.entry(for: $0) != nil })
        #expect(!PrinterOptionText.detectionKeys.contains("sound_enable"))
    }
}

/// Renders the Lane B screens with sample data to PNG, for a visual check against the references.
/// PNG export for design review; heavy, so only with RENDER_PNGS=1 (TEST_RUNNER_RENDER_PNGS=1 for xcodebuild).
@Suite(.enabled(if: ProcessInfo.processInfo.environment["RENDER_PNGS"] != nil)) @MainActor struct LaneBRenderTests {
    private static let outDir = URL(fileURLWithPath: ProcessInfo.processInfo.environment["LANEB_RENDER_DIR"]
        ?? NSTemporaryDirectory() + "laneB-render")

    private func render<V: View>(_ view: V, name: String, scheme: ColorScheme) throws {
        let framed = view.environment(\.settingsStaticLayout, true)
            .frame(width: 393, height: 760)
            .background(scheme == .dark ? Color.black : Color.white)
            .environment(\.colorScheme, scheme)
        let renderer = ImageRenderer(content: framed)
        renderer.scale = 2
        let image = try #require(renderer.uiImage)
        try FileManager.default.createDirectory(at: Self.outDir, withIntermediateDirectories: true)
        try #require(image.pngData()).write(to: Self.outDir.appending(path: "\(name)-\(scheme == .dark ? "dark" : "light").png"))
    }

    private func session() -> BridgeSession {
        BridgeSession(config: BridgeConfig(baseURL: URL(string: "https://bridge.example.com")!, accessClientID: "", accessClientSecret: "",
                                           token: "t", deviceToken: "d"), persist: { _ in })
    }

    private func loadedOptions() async -> PrinterOptionsModel {
        let gateway = FakeExtrasGateway()
        gateway.api.optionsResult = .success(PrinterOptions(
            options: [PrinterOption(key: "filament_tangle_detect", enabled: true), PrinterOption(key: "nozzle_blob_detect", enabled: false),
                      PrinterOption(key: "first_layer_inspector", enabled: true), PrinterOption(key: "sound_enable", enabled: true),
                      PrinterOption(key: "auto_recovery", enabled: true)],
            calibrations: ["bed_leveling", "vibration"]))
        let model = PrinterOptionsModel(gateway: gateway)
        await model.load()
        return model
    }

    @Test(arguments: [ColorScheme.light, .dark])
    func `screens render`(scheme: ColorScheme) async throws {
        let s = session()
        let dashboard = DashboardModel(session: s)
        let options = await loadedOptions()
        try render(DeviceSettingsView(dashboard: dashboard, onUnpair: {}, options: options), name: "device-settings", scheme: scheme)
        try render(PrintOptionsView(model: options, dashboard: dashboard), name: "print-options", scheme: scheme)
        try render(CalibrationView(model: options, dashboard: dashboard), name: "calibration", scheme: scheme)
        let safetyGateway = FakeExtrasGateway()
        safetyGateway.api.safetyResult = .success(SafetySettings(door: .init(supported: true, mode: .warning)))
        let safety = SafetySettingsModel(gateway: safetyGateway)
        await safety.load()
        try render(SafetyOptionsView(dashboard: dashboard, model: safety), name: "safety", scheme: scheme)
        let cameraModel = CameraSettingsModel(gateway: FakeExtrasGateway())
        try render(LiveviewSettingsView(dashboard: dashboard, camera: cameraModel), name: "liveview", scheme: scheme)
        try render(AMSSettingsView(dashboard: dashboard, model: AMSSettingsModel(gateway: FakeExtrasGateway())), name: "ams-settings", scheme: scheme)
        try render(FirmwareView(session: s), name: "firmware", scheme: scheme)
        try render(MeRootView(session: s, dashboard: dashboard, onUnpair: {}), name: "me", scheme: scheme)
        try render(SettingsView(session: s, onUnpair: {}), name: "settings", scheme: scheme)

        let history = HistoryModel(gateway: FakeExtrasGateway())
        let entries = [HistoryEntry(id: "1", file: "Desk_Organizer_Draft", endedAt: .now, durationSeconds: 19_800, result: .success),
                       HistoryEntry(id: "2", file: "Decorative deer voronoi V2", endedAt: .now, durationSeconds: 3_120, result: .failed),
                       HistoryEntry(id: "3", file: "Car Cup Holder Expander", endedAt: .now, durationSeconds: 13_700, result: .stopped)]
        let list = VStack(spacing: Spacing.m) { ForEach(entries) { HistoryRow(model: history, entry: $0) } }.padding(Spacing.l)
            .background(SettingsColors.page)
        try render(list, name: "history", scheme: scheme)
        try render(FilesTabStrip(selection: .constant(.timelapse)).padding(Spacing.l), name: "files-tabs", scheme: scheme)
    }
}
