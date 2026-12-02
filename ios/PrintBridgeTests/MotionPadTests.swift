import SwiftUI
import Testing
@testable import PrintBridge

@Suite struct MotionPadTests {
    private let center = CGPoint(x: 100, y: 100)
    private let radius: CGFloat = 100

    private func hit(dx: CGFloat, dy: CGFloat) -> MotionPadGeometry.Hit? {
        MotionPadGeometry.hit(CGPoint(x: center.x + dx, y: center.y + dy), center: center, radius: radius)
    }

    private func jog(_ axis: JogAxis, _ dir: JogDirection, _ ring: MotionPadGeometry.Ring) -> MotionPadGeometry.Hit {
        .segment(.init(axis: axis, direction: dir, ring: ring))
    }

    @Test func `centre is home and outside is nothing`() {
        #expect(hit(dx: 0, dy: 0) == .home)
        #expect(hit(dx: 20, dy: -10) == .home)
        #expect(hit(dx: 101, dy: 0) == nil)
        #expect(hit(dx: 80, dy: 80) == nil)  // corner of the square, outside the circle
    }

    @Test func `inner ring is 1 mm and outer ring is 10 mm in all four directions`() {
        #expect(hit(dx: 0, dy: -45) == jog(.y, .plus, .fine))
        #expect(hit(dx: 0, dy: 45) == jog(.y, .minus, .fine))
        #expect(hit(dx: -45, dy: 0) == jog(.x, .minus, .fine))
        #expect(hit(dx: 45, dy: 0) == jog(.x, .plus, .fine))
        #expect(hit(dx: 0, dy: -85) == jog(.y, .plus, .coarse))
        #expect(hit(dx: 0, dy: 85) == jog(.y, .minus, .coarse))
        #expect(hit(dx: -85, dy: 0) == jog(.x, .minus, .coarse))
        #expect(hit(dx: 85, dy: 0) == jog(.x, .plus, .coarse))
    }

    @Test func `ring and home boundaries`() {
        #expect(hit(dx: 26, dy: 0) == .home)
        #expect(hit(dx: 28, dy: 0) == jog(.x, .plus, .fine))
        #expect(hit(dx: 62, dy: 0) == jog(.x, .plus, .fine))
        #expect(hit(dx: 64, dy: 0) == jog(.x, .plus, .coarse))
        #expect(hit(dx: 99, dy: 0) == jog(.x, .plus, .coarse))
    }

    @Test func `quadrants split on the diagonals`() {
        #expect(hit(dx: 30, dy: -40) == jog(.y, .plus, .fine))   // steeper than 45 degrees: vertical
        #expect(hit(dx: 40, dy: -30) == jog(.x, .plus, .fine))
        #expect(hit(dx: -40, dy: 30) == jog(.x, .minus, .fine))
        #expect(hit(dx: -30, dy: 40) == jog(.y, .minus, .fine))
        #expect(hit(dx: 59, dy: 60) == jog(.y, .minus, .coarse))
        #expect(hit(dx: 60, dy: 59) == jog(.x, .plus, .coarse))
    }

    @Test func `drawn sector shapes agree with the hit test`() {
        let rect = CGRect(x: 0, y: 0, width: 200, height: 200)
        var checked = 0
        for x in stride(from: 3.0, to: 200, by: 7) {
            for y in stride(from: 3.0, to: 200, by: 7) {
                let point = CGPoint(x: x, y: y)
                guard case .segment(let expected)? = MotionPadGeometry.hit(point, center: center, radius: radius) else { continue }
                // Skip points within 1.5 pt of a boundary, where rounding of the arc path may differ.
                let dx = x - 100, dy = y - 100
                let d = (dx * dx + dy * dy).squareRoot()
                let nearBoundary = [27.0, 63.0, 100.0].contains { abs(d - $0) < 1.5 } || abs(abs(dx) - abs(dy)) < 1.5
                if nearBoundary { continue }
                let containing = MotionPadGeometry.segments.filter { AnnularSector(segment: $0).path(in: rect).contains(point) }
                #expect(containing == [expected], "point \(point)")
                checked += 1
            }
        }
        #expect(checked > 300)
    }

    @Test func `segments cover 8 distinct actions`() {
        #expect(MotionPadGeometry.segments.count == 8)
        #expect(Set(MotionPadGeometry.segments.map(\.id)).count == 8)
        let top = MotionPadGeometry.Segment(axis: .y, direction: .plus, ring: .coarse)
        #expect(top.accessibilityLabel == "Y plus 10 mm")
        #expect(MotionPadGeometry.Segment(axis: .x, direction: .minus, ring: .fine).accessibilityLabel == "X minus 1 mm")
    }

    @Test func `segment tap becomes a jog request`() throws {
        let segment = MotionPadGeometry.Segment(axis: .x, direction: .minus, ring: .coarse)
        let action = ControlAction.Jog(segment.axis, segment.direction, step: segment.step)
        let body = try JSONSerialization.jsonObject(with: action.body()) as? [String: Any]
        let params = try #require(body?["params"] as? [String: Any])
        #expect(body?["action"] as? String == "jog")
        #expect(params["axis"] as? String == "x" && params["dir"] as? String == "minus" && params["step"] as? Double == 10)
    }

    @Test func `bed buttons keep the Z sign convention and confirm only 10 mm up`() throws {
        #expect(BedMove.upMoves.map(\.title) == ["10 mm", "1 mm", "0.1 mm"])
        #expect(BedMove.downMoves.map(\.title) == ["1 mm", "10 mm"])
        #expect(BedMove.upMoves.allSatisfy { $0.direction == .minus })
        #expect(BedMove.downMoves.allSatisfy { $0.direction == .plus })
        #expect((BedMove.upMoves + BedMove.downMoves).allSatisfy { JogAxis.z.steps.contains($0.step) })
        #expect((BedMove.upMoves + BedMove.downMoves).filter(\.needsConfirmation) == [BedMove.up10])
    }

    @Test func `plate clear is sent only for the confirmed 10 mm bed up`() throws {
        func params(_ action: ControlAction.Jog) throws -> [String: Any] {
            let body = try JSONSerialization.jsonObject(with: action.body()) as? [String: Any]
            return try #require(body?["params"] as? [String: Any])
        }
        #expect(try params(BedMove.up10.action(plateClear: true))["plate_clear"] as? Bool == true)
        #expect(try params(BedMove.up10.action())["plate_clear"] == nil)
        #expect(try params(BedMove.up1.action(plateClear: true))["plate_clear"] == nil)
    }

    @Test func `extrude request params`() throws {
        let body = try JSONSerialization.jsonObject(with: ControlAction.Extrude(extruder: 1, direction: .out).body()) as? [String: Any]
        let params = try #require(body?["params"] as? [String: Any])
        #expect(body?["action"] as? String == "extrude")
        #expect(params["extruder"] as? Int == 1 && params["dir"] as? String == "out" && params.count == 2)
    }

    // MARK: state

    private func status(gcode: String = "IDLE", home: Int = 7, ams: Int = 0, active: Int = 1, right: Int = 231, left: Int = 25) throws -> PrinterStatus {
        let json = """
        {"print":{"gcode_state":"\(gcode)","home_flag":\(home),"ams_status":\(ams),
         "device":{"extruder":{"state":\(0x8002 | active << 4),"info":[
           {"id":0,"temp":\(250 << 16 | right),"snow":65280},{"id":1,"temp":\(250 << 16 | left),"snow":0}]}},
         "vir_slot":[{"id":"255","tray_type":"PETG"}],
         "ams":{"ams":[{"id":"0","info":"1001","tray":[{"id":"0","tray_type":"PLA"}]}]}}}
        """
        return PrinterStatus(state: try JSONDecoder().decode(JSONValue.self, from: Data(json.utf8)))
    }

    private func access(_ s: PrinterStatus) -> ControlAccess {
        ControlAccess(deviceTrusted: true, printerOnline: true, jobState: s.jobState, homed: s.isHomed, filamentChange: s.filamentChangeActive)
    }

    private func state(_ s: PrinterStatus) -> MotionState { MotionState(status: s, access: access(s)) }

    @Test func `motion state and pill`() throws {
        #expect(try state(status()) == .ready)
        #expect(try state(status(home: 0)) == .needsHome)
        #expect(try state(status(gcode: "RUNNING")) == .busy)
        #expect(try state(status(ams: 258)) == .filamentChange)
        let offline = try status()
        #expect(MotionState(status: offline, access: ControlAccess(deviceTrusted: false, printerOnline: true, jobState: .idle, homed: true)) == .unavailable)
        #expect(MotionState.ready.pillText == "Homed · printer idle")
        #expect(MotionState.needsHome.pillText == "Home first")
        #expect(MotionState.busy.pillText == "Printer busy")
        #expect(MotionState.filamentChange.pillText == "Filament change in progress")
        #expect(MotionState.needsHome.homeEnabled && !MotionState.needsHome.jogEnabled)
        #expect(!MotionState.busy.homeEnabled && !MotionState.filamentChange.homeEnabled)
        #expect(MotionState.ready.reason == nil && MotionState.busy.reason != nil)
    }

    private func block(_ s: PrinterStatus, extruder id: Int) -> ExtrudeBlock? {
        let extruder = s.extruders.first { $0.id == id }
        return ExtrudeBlock.evaluate(state: state(s), extruder: extruder, side: id == 0 ? "Right" : "Left",
                                     material: extruder.flatMap(s.loadedMaterial(of:)))
    }

    @Test func `extrude availability`() throws {
        // Left (1) active and cold with PLA (min 190); right (0) hot with PETG (min 220) but not active.
        let s = try status(active: 1, right: 231, left: 25)
        #expect(block(s, extruder: 1) == .cold(minimum: 190))
        #expect(block(s, extruder: 0) == .inactive(side: "Right"))
        #expect(try block(status(active: 0, right: 231), extruder: 0) == nil)
        #expect(try block(status(active: 0, right: 219), extruder: 0) == .cold(minimum: 220))  // PETG needs 220
        #expect(try block(status(gcode: "RUNNING", active: 0), extruder: 0) == .printer(.busy))
        #expect(try block(status(ams: 258, active: 0), extruder: 0) == .printer(.filamentChange))
        #expect(try block(status(home: 0, active: 0), extruder: 0) == nil)  // extruding does not need homing
        #expect(ExtrudeLimits.minTemp(material: nil) == 190)
        #expect(ExtrudeLimits.minTemp(material: "pa-cf") == 270)
    }

    @Test func `loaded material per extruder`() throws {
        let s = try status()
        #expect(s.loadedMaterial(of: s.extruders.first { $0.id == 0 }!) == "PETG")
        #expect(s.loadedMaterial(of: s.extruders.first { $0.id == 1 }!) == "PLA")
    }

    // MARK: render

    static let outputDir = NSTemporaryDirectory() + "motion-render"

    @Test func `renders light and dark PNGs`() throws {
        try FileManager.default.createDirectory(atPath: Self.outputDir, withIntermediateDirectories: true)
        let variants: [(String, PrinterStatus)] = [("ready", try status(active: 0)), ("needs-home", try status(home: 0)), ("busy", try status(gcode: "RUNNING"))]
        for (name, s) in variants {
            for (scheme, style) in [(ColorScheme.light, UIUserInterfaceStyle.light), (.dark, .dark)] {
                let view = MotionPadSection(state: state(s), isBusy: false, outcome: nil, send: { _ in }, requestHome: {}, requestBedMove: { _ in })
                    .padding(16).frame(width: 393).background(Palette.surface.color)
                    .environment(\.colorScheme, scheme)
                let renderer = ImageRenderer(content: view)
                renderer.scale = 3
                var png: Data?
                UITraitCollection(userInterfaceStyle: style).performAsCurrent { png = renderer.uiImage?.pngData() }
                try #require(png).write(to: URL(fileURLWithPath: "\(Self.outputDir)/motion-\(name)-\(scheme == .dark ? "dark" : "light").png"))
            }
        }
    }

    // MARK: fans

    private func fans(_ json: String) throws -> PrinterStatus.FanSpeeds {
        PrinterStatus.FanSpeeds(print: try JSONDecoder().decode(JSONValue.self, from: Data(json.utf8)))
    }

    @Test func `fan gears parse from strings and numbers`() throws {
        let strings = try fans(#"{"cooling_fan_speed":"0","big_fan1_speed":"15","big_fan2_speed":"3","heatbreak_fan_speed":"11"}"#)
        #expect(strings.part == 0 && strings.aux == 100 && strings.chamber == 20)
        let numbers = try fans(#"{"cooling_fan_speed":15,"big_fan1_speed":0,"big_fan2_speed":8}"#)
        #expect(numbers.part == 100 && numbers.aux == 0 && numbers.chamber == 50)
        #expect(try fans("{}").part == nil)
        #expect(try fans(#"{"cooling_fan_speed":"abc"}"#).part == nil)
    }

    @Test func `fan gear bytes are used when present`() throws {
        let f = try fans(#"{"fan_gear":3342336,"cooling_fan_speed":"15"}"#)  // 0x330000: chamber 51/255
        #expect(f.part == 0 && f.aux == 0 && f.chamber == 20)
    }

    @Test func `airduct parts win over the gears`() throws {
        let json = #"""
        {"big_fan2_speed":"15","device":{"airduct":{"modeCur":0,"parts":[
          {"func":0,"id":16,"state":0,"tar_state":0},{"func":1,"id":32,"state":40},
          {"func":2,"id":48,"state":20,"tar_state":20},{"func":4,"id":96,"state":90}]}}}
        """#
        let f = try fans(json)
        #expect(f.part == 0 && f.aux == 40 && f.chamber == 20)
    }

    @Test func `fan label shows target and live when they differ`() {
        #expect(FanDisplay.text(local: nil, live: 20) == "20%")
        #expect(FanDisplay.text(local: 20, live: 20) == "20%")
        #expect(FanDisplay.text(local: 60, live: 20) == "target 60% · now 20%")
        #expect(FanDisplay.text(local: 60, live: nil) == "target 60% · now unknown")
        #expect(FanDisplay.shown(local: nil, live: 30) == 30)
        #expect(FanDisplay.shown(local: 70, live: 30) == 70)
    }
}
