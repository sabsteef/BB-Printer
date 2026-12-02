import SwiftUI
import Testing
import UIKit
@testable import PrintBridge

/// Renders the Devices screens with sample data to PNG files for a visual check against the references.
/// The folder can be moved with the DEVICES_RENDER_DIR environment variable.
/// PNG export for design review; heavy, so only with RENDER_PNGS=1 (TEST_RUNNER_RENDER_PNGS=1 for xcodebuild).
@Suite(.enabled(if: ProcessInfo.processInfo.environment["RENDER_PNGS"] != nil)) @MainActor struct DevicesRenderTests {
    private static let outDir = URL(fileURLWithPath: ProcessInfo.processInfo.environment["DEVICES_RENDER_DIR"]
        ?? NSTemporaryDirectory() + "laneA-render")

    private static func state(printing: Bool) -> JSONValue {
        let packedL = (0 << 16) | 26, packedR = (0 << 16) | 27
        let hotL = (220 << 16) | 118
        let json = """
        {"print":{"gcode_state":"\(printing ? "RUNNING" : "IDLE")","print_error":0,"hms":[],
          "subtask_name":"Benchy_0.2mm_PLA","mc_percent":\(printing ? 42 : 0),"mc_remaining_time":56,
          "layer_num":88,"total_layer_num":210,"spd_lvl":2,"home_flag":7,
          "bed_temper":27,"bed_target_temper":0,"nozzle_diameter":"0.4",
          "device":{"extruder":{"state":16,"info":[{"id":0,"temp":\(packedR)},{"id":1,"temp":\(printing ? hotL : packedL)}]},
                    "ctc":{"info":{"temp":29}}},
          "lights_report":[{"node":"chamber_light","mode":"on"}],
          "cooling_fan_speed":"0","big_fan1_speed":"0","big_fan2_speed":"0",
          "ams":{"ams":[{"id":"0","info":"3","humidity_raw":"52","tray":[
              {"id":"0","tray_type":"ABS","tray_color":"1E5BB8FF","state":11,"remain":80},
              {"id":"1","tray_type":"PLA","tray_color":"E53935FF","state":11,"remain":55},
              {"id":"2","tray_type":"PETG","tray_color":"43A047FF","state":11,"remain":30},
              {"id":"3","state":10}]}]},
          "vir_slot":[{"id":"255","tray_type":"TPU","tray_color":"FFFFFFFF","state":11},{"id":"254","state":10}]}}
        """
        return try! JSONDecoder().decode(JSONValue.self, from: Data(json.utf8))
    }

    private func model(printing: Bool = false) -> DashboardModel {
        let server = StubServer()
        let session = BridgeSession(config: { var c = server.config; c.deviceToken = "t"; return c }(),
                                    persist: { _ in }, makeClient: { server.client($0) })
        let model = DashboardModel(session: session)
        model.seedForRender(state: Self.state(printing: printing))
        return model
    }

    private func snap<V: View>(_ view: V, name: String, dark: Bool, size: CGSize = CGSize(width: 430, height: 932)) async throws {
        let scene = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first
        let window = scene.map { UIWindow(windowScene: $0) } ?? UIWindow()
        window.frame = CGRect(origin: .zero, size: size)
        window.overrideUserInterfaceStyle = dark ? .dark : .light
        window.rootViewController = UIHostingController(rootView: view)
        window.isHidden = false
        window.layoutIfNeeded()
        try await Task.sleep(for: .milliseconds(600))
        let image = UIGraphicsImageRenderer(size: size).image { _ in
            window.drawHierarchy(in: CGRect(origin: .zero, size: size), afterScreenUpdates: true)
        }
        try FileManager.default.createDirectory(at: Self.outDir, withIntermediateDirectories: true)
        try #require(image.pngData()).write(to: Self.outDir.appendingPathComponent("\(name)-\(dark ? "dark" : "light").png"))
        window.isHidden = true
    }

    private struct Shell<Content: View>: View {
        @ViewBuilder var content: Content
        @State private var selection = 1
        var body: some View {
            TabView(selection: $selection) {
                Tab("Modellen", systemImage: "cube", value: 0) { Color.clear }
                Tab("Apparaten", systemImage: "printer", value: 1) { NavigationStack { content } }
                Tab("Ik", systemImage: "person.crop.circle", value: 2) { Color.clear }
            }
            .tint(Palette.accent.color)
        }
    }

    private struct Sheet<Content: View>: View {
        var height: CGFloat
        @ViewBuilder var content: Content
        var body: some View {
            VStack(spacing: 0) {
                Color.black.opacity(0.35)
                content.frame(height: height).frame(maxWidth: .infinity, alignment: .top)
                    .background(Palette.surface.color)
                    .clipShape(.rect(topLeadingRadius: 20, topTrailingRadius: 20))
            }
            .background(Palette.page.color)
        }
    }

    @Test func `renders Devices screens`() async throws {
        for dark in [false, true] {
            let idle = model(), busy = model(printing: true)
            let controls = ControlsModel(session: idle.session)
            let status = try #require(idle.status)
            try await snap(Shell { DevicesHomeView(model: idle) }, name: "devices-idle", dark: dark)
            try await snap(Shell { DevicesHomeView(model: busy) }, name: "devices-printing", dark: dark)
            try await snap(NavigationStack { DeviceControlView(model: idle) }, name: "control", dark: dark)
            try await snap(Sheet(height: 420) { SpeedSheet(controls: controls, status: status, enabled: true) },
                           name: "sheet-speed", dark: dark)
            try await snap(Sheet(height: 650) { NozzleSheet(controls: controls, status: status, access: idle.controlAccess(for: status),
                                                           initialID: nil, editTemperature: { _ in }) },
                           name: "sheet-nozzle", dark: dark)
            try await snap(Sheet(height: 650) { TemperatureSheet(controls: controls, status: status, target: .bed) },
                           name: "sheet-bed", dark: dark)
            try await snap(Sheet(height: 650) { TemperatureSheet(controls: controls, status: status, target: .chamber) },
                           name: "sheet-chamber", dark: dark)
            try await snap(Sheet(height: 640) { FanSheet(controls: controls, speeds: status.fans, enabled: true, printing: false) },
                           name: "sheet-fans", dark: dark)
            try await snap(NavigationStack { MotionPage(dashboard: idle, status: status, controls: controls) },
                           name: "motion", dark: dark)
        }
        #expect(FileManager.default.fileExists(atPath: Self.outDir.appendingPathComponent("control-light.png").path))
    }
}
