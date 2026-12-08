import SwiftUI
import Testing
@testable import BBPrinter

@Suite struct AMSVisualLogicTests {
    private func unit(id: Int, type: Int? = 3, attach: Int? = nil, dry: Int? = nil) -> AMSStatus.Unit {
        AMSStatus.Unit(id: id, humidityPercent: nil, temperature: nil, dryingMinutesLeft: dry, slots: [], typeCode: type, extruderAttach: attach)
    }

    private func spool(material: String? = "PLA", color: String? = "FF0000FF", remain: Int? = nil) -> AMSStatus.Spool {
        AMSStatus.Spool(id: 0, material: material, subBrand: nil, colorHex: color, remainPercent: remain)
    }

    @Test func `unit and slot labels`() {
        #expect(AMSVisual.unitLabel(unit(id: 0)) == "A")
        #expect(AMSVisual.unitLabel(unit(id: 2)) == "C")
        #expect(AMSVisual.unitLabel(unit(id: 128, type: 4)) == "HT1")
        #expect(AMSVisual.unitLabel(unit(id: 129, type: 4)) == "HT2")
        #expect(AMSVisual.slotLabel(unit: unit(id: 1), slot: 1) == "B2")
        #expect(AMSVisual.slotLabel(unit: unit(id: 128, type: 4), slot: 0) == "HT1")
        #expect(AMSVisual.externalLabel(254, count: 2) == "External left")
        #expect(AMSVisual.externalLabel(255, count: 2) == "External right")
        #expect(AMSVisual.externalLabel(254, count: 1) == "External")
    }

    @Test func `caption and side`() {
        #expect(AMSVisual.caption(unit(id: 0, attach: 1), dual: true) == "A · Left")
        #expect(AMSVisual.caption(unit(id: 1, attach: 0), dual: true) == "B · Right")
        #expect(AMSVisual.caption(unit(id: 1, attach: 0xE), dual: true) == "B · Right")
        #expect(AMSVisual.caption(unit(id: 1), dual: false) == "B")
    }

    @Test func `humidity text prefers percent then level letter`() {
        var u = unit(id: 0)
        #expect(AMSVisual.humidityText(u) == nil)
        u.humidityLevel = 2
        #expect(AMSVisual.humidityText(u) == "B")
        let withPercent = AMSStatus.Unit(id: 0, humidityPercent: 18, temperature: nil, dryingMinutesLeft: nil, slots: [], humidityLevel: 2)
        #expect(AMSVisual.humidityText(withPercent) == "18%")
    }

    @Test func `scene puts left units left, right units right and keeps frames inside the width`() {
        let specs: [AMSSceneLayout.UnitSpec] = [.init(id: 0, slotCount: 4, isHighTemp: false, side: .left),
                                                .init(id: 1, slotCount: 4, isHighTemp: false, side: .right)]
        let l = AMSSceneLayout(width: 326, units: specs, large: false)
        #expect(l.dashedX == 163)
        #expect(l.units[0].housing.maxX + l.pillWidth < 163)
        #expect(l.units[1].housing.minX > 163)
        for u in l.units { #expect(u.pill.maxX <= 326 && u.housing.minX >= 0 && u.spools.count == 4) }
    }

    @Test func `one side only uses the full width and has no separator`() {
        let l = AMSSceneLayout(width: 326, units: [.init(id: 0, slotCount: 4, isHighTemp: false, side: .right)], large: false)
        #expect(l.dashedX == nil)
        #expect(l.units[0].housing.width > 200)
    }

    @Test func `HT housing is narrower than a four slot unit`() {
        let l = AMSSceneLayout(width: 326, units: [.init(id: 0, slotCount: 4, isHighTemp: false, side: .left),
                                                   .init(id: 128, slotCount: 1, isHighTemp: true, side: .right)], large: false)
        #expect(l.units[1].housing.width < l.units[0].housing.width)
    }

    @Test func `attach nibble is parsed from info`() throws {
        let json = #"{"print":{"ams":{"ams":[{"id":"0","info":"2103","tray":[]}]}}}"#
        let status = PrinterStatus(state: try JSONDecoder().decode(JSONValue.self, from: Data(json.utf8)))
        #expect(status.ams.units[0].typeCode == 3 && status.ams.units[0].extruderAttach == 1)
    }

    @Test func `drying text only for drying capable units`() {
        #expect(AMSVisual.dryingText(unit(id: 0, type: 1)) == nil)
        #expect(AMSVisual.dryingText(unit(id: 0)) == "Inactive")
        #expect(AMSVisual.dryingText(unit(id: 0, dry: 75)) == "Drying · \(AMSVisual.duration(75)) left")
    }

    @Test func `text colour has at least 4.5 contrast on any filament colour`() {
        for hex: UInt32 in [0xFFFFFF, 0x000000, 0xFF0000, 0x00FF00, 0x0000FF, 0xFFFF00, 0x7F7E83, 0xB9D9EB, 0x161616, 0xFF6A13, 0x808080] {
            let color = RGB(hex: hex)
            let text = AMSVisual.prefersDarkText(on: color) ? RGB(hex: 0) : RGB(hex: 0xFFFFFF)
            #expect(color.contrast(with: text) >= 4.5, "hex \(String(hex, radix: 16))")
        }
        #expect(AMSVisual.prefersDarkText(on: RGB(hex: 0xFFFFFF)))
        #expect(!AMSVisual.prefersDarkText(on: RGB(hex: 0x161616)))
    }

    @Test func `white and black need a strong border`() {
        #expect(AMSVisual.needsStrongBorder(RGB(hex: 0xFFFFFF)))
        #expect(AMSVisual.needsStrongBorder(RGB(hex: 0x000000)))
        #expect(!AMSVisual.needsStrongBorder(RGB(hex: 0xFF0000)))
    }

    @Test func `fill classification`() {
        #expect(AMSVisual.fill(for: spool(material: nil, color: nil)) == .empty)
        #expect(AMSVisual.fill(for: spool(color: nil)) == .unknown)
        #expect(AMSVisual.fill(for: spool(color: "zzz")) == .unknown)
        #expect(AMSVisual.fill(for: spool(color: "FFFFFF00")) == .transparent)
        #expect(AMSVisual.fill(for: spool(color: "FF0000FF")) == .solid(RGB(hex: 0xFF0000)))
    }

    @Test func `colour names`() {
        let names: [(UInt32, String)] = [(0xFFFFFF, "white"), (0x161616, "black"), (0x7F7E83, "gray"), (0xE53935, "red"),
                                         (0xFF8800, "orange"), (0xFFE000, "yellow"), (0x2E9E3E, "green"), (0x1E5BD8, "blue"),
                                         (0x8E3FBF, "purple"), (0xFF77AA, "pink"), (0x7A4A2A, "brown")]
        for (hex, name) in names { #expect(AMSVisual.colorName(RGB(hex: hex)) == name, "\(name)") }
    }

    @Test func `accessibility label`() {
        #expect(AMSVisual.accessibilityLabel(name: "Slot A2", spool: spool(remain: 80), isActive: true) == "Slot A2, PLA, red, 80 percent left, read by the printer, active")
        #expect(AMSVisual.accessibilityLabel(name: "Slot A3", spool: spool(material: nil, color: nil), isActive: false) == "Slot A3, empty")
        #expect(AMSVisual.accessibilityLabel(name: "Slot A1", spool: spool(color: nil), isActive: false) == "Slot A1, PLA, color unknown, set by hand")
    }
}

/// Renders the component with sample data to PNG for visual review (not asserted pixel by pixel).
/// PNG export for design review; heavy, so only with RENDER_PNGS=1 (TEST_RUNNER_RENDER_PNGS=1 for xcodebuild).
@Suite(.enabled(if: ProcessInfo.processInfo.environment["RENDER_PNGS"] != nil)) @MainActor struct AMSVisualRenderTests {
    static let outputDir = NSTemporaryDirectory() + "ams-render"

    static let report = #"""
    {"print":{"device":{"extruder":{"state":16,"info":[
        {"id":0,"temp":25,"snow":0},{"id":1,"temp":15073510,"snow":1}]}},
      "ams":{"ams":[
        {"id":"0","info":"2103","humidity_raw":"24","temp":"27.5","dry_time":0,"tray":[
          {"id":"0","tray_type":"PLA","tray_color":"000000FF","remain":-1},
          {"id":"1","tray_type":"PLA","tray_sub_brands":"PLA Basic","tray_color":"E53935FF","remain":80},
          {"id":"2","tray_type":"PETG","tray_color":"FFFFFFFF","remain":45},
          {"id":"3","state":10}]},
        {"id":"1","info":"2003","humidity_raw":"17","temp":"24.4","dry_time":75,"tray":[
          {"id":"0","tray_type":"PETG","tray_color":"FFE000FF","remain":12},
          {"id":"1","tray_type":"ABS","tray_color":"1E5BD8FF","remain":66},
          {"id":"2","tray_type":"TPU"},
          {"id":"3","tray_type":"PLA","tray_color":"FFFFFF00","remain":34}]},
        {"id":"128","info":"2004","humidity_raw":"9","temp":"31","dry_time":0,"tray":[
          {"id":"0","tray_type":"PA-CF","tray_color":"7F7E83FF","remain":90}]}]},
      "nozzle_diameter":"0.4",
      "vir_slot":[{"id":"255","tray_type":"PETG","tray_color":"2E9E3EFF","remain":0},{"id":"254","state":10}]}}
    """#

    static func status() throws -> PrinterStatus {
        PrinterStatus(state: try JSONDecoder().decode(JSONValue.self, from: Data(report.utf8)))
    }

    @Test func `sample data decodes into the expected layout`() throws {
        let s = try Self.status()
        #expect(s.ams.units.map(\.id) == [0, 1, 128])
        #expect(s.activeTray == TrayRef(amsID: 0, slot: 1))
        #expect(s.ams.externalSpools.map(\.id) == [254, 255])
    }

    private struct Sample: View {
        let status: PrinterStatus
        let large: Bool
        var solo = false
        var body: some View {
            VStack(alignment: .leading, spacing: Spacing.s) {
                Card {
                    VStack(alignment: .leading, spacing: Spacing.s) {
                        HStack {
                            Text("Filament").font(Typography.sectionTitle)
                            Spacer()
                            if !large { Text("Meer").font(Typography.cardTitle).foregroundStyle(.tint) }
                        }
                        AMSScene(ams: solo ? status.ams.only(unitID: status.ams.units[0].id) : status.ams, activeTray: status.activeTray,
                                 extruders: status.extruders, nozzleDiameter: status.nozzleDiameter, isLarge: large, isSolo: solo,
                                 selectedSlot: solo ? AMSSlotRef(amsID: status.ams.units[0].id, slot: 1) : nil) { _, content in content }
                        if large {
                            HStack {
                                Label("Drogen", systemImage: "sun.max").buttonStyleLike()
                                Spacer()
                                Label("Ontladen", systemImage: "arrow.up.to.line").buttonStyleLike()
                                Label("Laden", systemImage: "arrow.down.to.line").buttonStyleLike()
                            }
                        }
                    }
                }
            }
            .padding()
            .frame(width: 390)
            .background(Color(.systemBackground))
        }
    }

    /// Variants of the sample report: both AMS units + externals, AMS + HT, single AMS.
    static func variant(_ name: String) throws -> PrinterStatus {
        var json = try #require(try JSONSerialization.jsonObject(with: Data(report.utf8)) as? [String: Any])
        var print = json["print"] as! [String: Any]
        var ams = print["ams"] as! [String: Any]
        var units = ams["ams"] as! [[String: Any]]
        switch name {
        case "two": units = Array(units.prefix(2))
        case "ht": units = [units[1], units[2]]
        default: units = [units[0]]; print["vir_slot"] = [[String: Any]]()
        }
        ams["ams"] = units; print["ams"] = ams; json["print"] = print
        let data = try JSONSerialization.data(withJSONObject: json)
        return PrinterStatus(state: try JSONDecoder().decode(JSONValue.self, from: data))
    }

    @Test func `renders light and dark PNGs`() throws {
        try FileManager.default.createDirectory(atPath: Self.outputDir, withIntermediateDirectories: true)
        let cases: [(String, Bool, Bool)] = [("two", false, false), ("two", true, false), ("ht", false, false), ("single", false, false),
                                             ("single", true, false), ("two", true, true)]
        for (variant, large, solo) in cases {
            let status = try Self.variant(variant)
            for (scheme, style) in [(ColorScheme.light, UIUserInterfaceStyle.light), (.dark, .dark)] {
                let renderer = ImageRenderer(content: Sample(status: status, large: large, solo: solo).environment(\.colorScheme, scheme))
                renderer.scale = 3
                var png: Data?
                UITraitCollection(userInterfaceStyle: style).performAsCurrent { png = renderer.uiImage?.pngData() }
                try #require(png).write(to: URL(fileURLWithPath: "\(Self.outputDir)/\(solo ? "solo" : large ? "detail" : "dashboard")-\(variant)-\(scheme == .dark ? "dark" : "light").png"))
            }
        }
    }
}

private extension View {
    func buttonStyleLike() -> some View {
        self.font(.subheadline).padding(.horizontal, 12).frame(minHeight: 44)
            .background(Color.accentColor.opacity(0.15), in: .capsule)
    }
}
