import Foundation
import Testing
@testable import PrintBridge

@Suite struct ControlsTests {
    private func json(_ action: some BridgeAction) throws -> String {
        let object = try JSONSerialization.jsonObject(with: action.body())
        let sorted = try JSONSerialization.data(withJSONObject: object, options: [.sortedKeys])
        return String(decoding: sorted, as: UTF8.self)
    }

    @Test func `actions encode as action plus params`() throws {
        #expect(try json(ControlAction.NozzleTemp(extruder: 1, temp: 220)) == #"{"action":"nozzle_temp","params":{"extruder":1,"temp":220}}"#)
        #expect(try json(ControlAction.BedTemp(temp: 0)) == #"{"action":"bed_temp","params":{"temp":0}}"#)
        #expect(try json(ControlAction.ChamberTemp(temp: 45)) == #"{"action":"chamber_temp","params":{"temp":45}}"#)
        #expect(try json(ControlAction.Fan(fan: "aux", percent: 50)) == #"{"action":"fan","params":{"fan":"aux","percent":50}}"#)
        #expect(try json(ControlAction.Home(plateClear: true)) == #"{"action":"home","params":{"plate_clear":true}}"#)
        #expect(try json(ControlAction.Jog(.z, .minus, step: 10)) == #"{"action":"jog","params":{"axis":"z","dir":"minus","step":10}}"#)
        #expect(try json(ControlAction.Jog(.z, .minus, step: 10, plateClear: true)) == #"{"action":"jog","params":{"axis":"z","dir":"minus","plate_clear":true,"step":10}}"#)
    }

    @Test func `jog step sizes are fixed per axis`() {
        #expect(JogAxis.x.steps == [1, 10])
        #expect(JogAxis.y.steps == [1, 10])
        #expect(JogAxis.z.steps == [0.1, 1, 10])
        #expect(JogAxis.z.steps(for: .minus) == [0.1, 1, 10])
        #expect(JogAxis.z.needsPlateClear(.minus, step: 10))
        #expect(!JogAxis.z.needsPlateClear(.minus, step: 1) && !JogAxis.z.needsPlateClear(.plus, step: 10))
        #expect(JogAxis.z.steps(for: .plus) == [0.1, 1, 10])
        #expect(JogAxis.x.steps(for: .minus) == [1, 10])
    }

    @Test func `home flag is read as unsigned 32-bit`() {
        #expect(!PrinterStatus.homed(nil))
        #expect(!PrinterStatus.homed(0))
        #expect(!PrinterStatus.homed(-1067098984))  // live idle value, low bits clear
        #expect(PrinterStatus.homed(-1067098984 | 7))
        #expect(!PrinterStatus.homed(3))
        #expect(PrinterStatus.homed(7))
    }

    @Test func `filament change blocks controls`() throws {
        func status(_ value: Int) throws -> PrinterStatus {
            PrinterStatus(state: try JSONDecoder().decode(JSONValue.self, from: Data("{\"print\":{\"ams_status\":\(value)}}".utf8)))
        }
        #expect(try status(258).filamentChangeActive)
        #expect(try status(263).filamentChangeActive)
        #expect(try !status(768).filamentChangeActive)
        #expect(try !status(0).filamentChangeActive)
        let busy = ControlAccess(deviceTrusted: true, printerOnline: true, jobState: .idle, homed: true, filamentChange: true)
        #expect(!busy.temperature && !busy.fans && !busy.motion && !busy.jog)
    }

    @Test func `jog needs all axes homed`() {
        let idle = ControlAccess(deviceTrusted: true, printerOnline: true, jobState: .idle, homed: false)
        #expect(idle.motion && !idle.jog)
        #expect(ControlAccess(deviceTrusted: true, printerOnline: true, jobState: .idle, homed: true).jog)
        #expect(!ControlAccess(deviceTrusted: true, printerOnline: true, jobState: .running, homed: true).jog)
    }

    @Test func `temperature limits match the bridge`() {
        #expect(TemperatureTarget.nozzle(0).range == 150...300)
        #expect(TemperatureTarget.bed.range == 30...120)
        #expect(TemperatureTarget.chamber.range == 40...65)
        for target in [TemperatureTarget.nozzle(1), .bed, .chamber] {
            #expect(target.isValid(0))
            #expect(target.isValid(target.range.lowerBound))
            #expect(target.isValid(target.range.upperBound))
            #expect(!target.isValid(target.range.lowerBound - 1))
            #expect(!target.isValid(target.range.upperBound + 1))
            #expect(target.presets.allSatisfy(target.isValid))
        }
    }

    @Test func `stepper walks between off and the limits`() {
        let nozzle = TemperatureTarget.nozzle(0)
        #expect(nozzle.stepped(0, by: 1) == 150)
        #expect(nozzle.stepped(150, by: -1) == 0)
        #expect(nozzle.stepped(0, by: -1) == 0)
        #expect(nozzle.stepped(220, by: 1) == 225)
        #expect(nozzle.stepped(300, by: 1) == 300)
        #expect(nozzle.stepped(152, by: -1) == 150)
    }

    @Test func `target builds the matching action`() throws {
        #expect(try json(TemperatureTarget.nozzle(0).action(temp: 200)).contains(#""action":"nozzle_temp""#))
        #expect(try json(TemperatureTarget.bed.action(temp: 60)).contains(#""action":"bed_temp""#))
        #expect(try json(TemperatureTarget.chamber.action(temp: 50)).contains(#""action":"chamber_temp""#))
    }

    @Test func `access follows the job state`() {
        func access(_ state: PrinterStatus.JobState, trusted: Bool = true, online: Bool = true) -> ControlAccess {
            ControlAccess(deviceTrusted: trusted, printerOnline: online, jobState: state)
        }
        for state in [PrinterStatus.JobState.running, .paused] {
            #expect(access(state).speed)
            #expect(!access(state).motion)
            #expect(access(state).temperature)
        }
        for state in [PrinterStatus.JobState.idle, .finished, .failed] {
            #expect(access(state).motion)
            #expect(!access(state).speed)
        }
        #expect(!access(.preparing).motion)
        #expect(!access(.preparing).speed)
        #expect(access(.idle, trusted: false) == ControlAccess(deviceTrusted: false, printerOnline: true, jobState: .idle))
        let locked = access(.idle, trusted: false)
        #expect(!locked.temperature && !locked.fans && !locked.motion && !locked.speed)
        let offline = access(.idle, online: false)
        #expect(!offline.temperature && !offline.fans && !offline.motion)
    }

    @Test func `refusal reasons have Dutch text`() {
        let error = BridgeError.preconditionFailed(code: "heater_off_during_print", message: "")
        #expect(ControlRefusalText.text(for: error).contains("print"))
        let ams = BridgeError.preconditionFailed(code: "state_stale", message: "")
        #expect(ControlRefusalText.text(for: ams) == RefusalText.text(for: ams))
        let stop = BridgeError.preconditionFailed(code: "error_requires_stop", message: "")
        #expect(ControlRefusalText.text(for: stop).contains("Stop"))
        for code in ControlRefusalText.reasons.keys { #expect(!(ControlRefusalText.reasons[code] ?? "").isEmpty) }
    }

    @Test func `reply decodes bridge warnings`() throws {
        let reply = try JSONDecoder().decode(CommandReply.self,
            from: Data(#"{"status":"sent","warnings":["temperature_change_during_print"]}"#.utf8))
        #expect(reply.warningText?.contains("temperature") == true)
        let none = try JSONDecoder().decode(CommandReply.self, from: Data(#"{"status":"sent"}"#.utf8))
        #expect(none.warningText == nil)
    }

    @Test func `status reads chamber and fans`() throws {
        let state = try JSONDecoder().decode(JSONValue.self, from: Data(#"""
        {"print":{"gcode_state":"IDLE","cooling_fan_speed":"15","big_fan1_speed":"0","big_fan2_speed":"8",
         "device":{"ctc":{"info":{"temp":4259883}}}}}
        """#.utf8))
        let status = PrinterStatus(state: state)
        #expect(status.hasChamberHeater)
        #expect(status.chamber == .init(current: 43, target: 65))
        #expect(status.fans.part == 100)
        #expect(status.fans.aux == 0)
        #expect(status.fans.chamber == 50)
        let plain = PrinterStatus(state: try JSONDecoder().decode(JSONValue.self, from: Data(#"{"print":{"chamber_temper":31}}"#.utf8)))
        #expect(!plain.hasChamberHeater)
        #expect(plain.chamber == .init(current: 31, target: nil))
    }
}
