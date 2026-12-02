import Foundation
import Testing
@testable import PrintBridge

@Suite struct DevicesPageTests {
    @Test func `header status follows connection and job`() {
        typealias S = DeviceHeaderStatus
        #expect(S(connection: .live, printerOnline: true, jobState: .idle) == S(connection: .live, printerOnline: true, jobState: nil))
        #expect(S(connection: .live, printerOnline: true, jobState: .idle).tone == .online)
        #expect(S(connection: .live, printerOnline: true, jobState: .running).tone == .busy)
        #expect(S(connection: .live, printerOnline: true, jobState: .paused).text == "Paused")
        #expect(S(connection: .live, printerOnline: false, jobState: .running).text == "Printer offline")
        #expect(S(connection: .offline("x"), printerOnline: true, jobState: .idle).text == "Offline")
        #expect(S(connection: .connecting, printerOnline: false, jobState: nil).tone == .offline)
    }

    @Test func `remaining time text`() {
        #expect(TaskCardText.remaining(minutes: 56).contains("56"))
        #expect(TaskCardText.remaining(minutes: 0) == TaskCardText.remaining(minutes: 1))
        let long = TaskCardText.remaining(minutes: 65)
        #expect(long.contains("1") && long.contains("5") && !long.contains("65"))
    }

    @Test func `speed levels carry their percentage`() {
        #expect(PrinterCommand.SpeedLevel.allCases.map(\.percent) == [50, 100, 124, 166])
    }

    @Test func `fans text counts running fans`() throws {
        func fans(_ json: String) throws -> PrinterStatus.FanSpeeds {
            PrinterStatus.FanSpeeds(print: try JSONDecoder().decode(JSONValue.self, from: Data(json.utf8)))
        }
        #expect(try DeviceControlView.fansText(fans("{}")) == "0 fans on")
        #expect(try DeviceControlView.fansText(fans(#"{"cooling_fan_speed":15}"#)) == "1 fan on")
        #expect(try DeviceControlView.fansText(fans(#"{"cooling_fan_speed":15,"big_fan1_speed":8}"#)) == "2 fans on")
    }

    @Test func `temperature presets are valid and bed presets follow the fixed set`() {
        #expect(TemperatureTarget.bed.presets == [35, 45, 90, 120])
        for target in [TemperatureTarget.nozzle(0), .bed, .chamber] { #expect(target.presets.allSatisfy(target.isValid)) }
    }

    @Test func `pad labels name the axis`() {
        let labels = MotionPadGeometry.segments.filter { $0.ring == .coarse }.map(\.axisLabel)
        #expect(Set(labels) == ["Y", "-Y", "X", "-X"])
    }
}
