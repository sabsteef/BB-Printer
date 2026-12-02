import Foundation
import Testing
@testable import PrintBridge

private typealias State = PrintActivityAttributes.ContentState

/// Sample payload from notes/architecture/2026-11-30-live-activity-push.md.
private let contractSample = """
{"state":"printing","progress":42,"remaining_min":75,"layer":120,"total_layers":300,
 "ends_at":1790000000,"stage":"Printen","active_nozzle":"left","hms_severity":"warning"}
"""

private func printer(_ print: String) -> PrinterStatus {
    PrinterStatus(state: try! JSONDecoder().decode(JSONValue.self, from: Data(#"{"print":\#(print)}"#.utf8)))
}

private let now = Date(timeIntervalSince1970: 1_790_000_000)

@Suite struct PrintActivityDecodingTests {
    @Test func decodesTheContractSample() throws {
        let state = try JSONDecoder().decode(State.self, from: Data(contractSample.utf8))
        #expect(state.state == .printing)
        #expect(state.progress == 42 && state.remainingMinutes == 75)
        #expect(state.layer == 120 && state.totalLayers == 300)
        #expect(state.endsAt == 1_790_000_000)
        #expect(state.stage == "Printen")
        #expect(state.activeNozzle == .left)
        #expect(state.hmsSeverity == .warning)
    }

    @Test func encodesSnakeCaseKeys() throws {
        let state = State(state: .paused, progress: 1, remainingMinutes: 2, layer: 3, totalLayers: 4, endsAt: 5)
        let json = try #require(String(data: try JSONEncoder().encode(state), encoding: .utf8))
        for key in ["remaining_min", "total_layers", "ends_at", "hms_severity"] { #expect(json.contains(key)) }
    }

    @Test func missingOptionalFieldsAndUnknownValuesStillDecode() throws {
        let json = #"{"state":"warming-up","progress":150,"hms_severity":"weird"}"#
        let state = try JSONDecoder().decode(State.self, from: Data(json.utf8))
        #expect(state.state == .error)
        #expect(state.progress == 100)
        #expect(state.hmsSeverity == .warning)
        #expect(state.stage == nil && state.activeNozzle == nil)
    }

    @Test func attributesUseSnakeCase() throws {
        let json = #"{"printer_name":"P","job_name":"J"}"#
        let attributes = try JSONDecoder().decode(PrintActivityAttributes.self, from: Data(json.utf8))
        #expect(attributes.printerName == "P" && attributes.jobName == "J")
    }

    @Test func timerRangeFollowsPercentAndRemaining() throws {
        // 50% done, 30 min left -> 60 min total -> started 60 min before the end.
        let state = State(state: .printing, progress: 50, remainingMinutes: 30, layer: 0, totalLayers: 0, endsAt: 10_000)
        let range = try #require(state.timerRange)
        #expect(range.upperBound.timeIntervalSince1970 == 10_000)
        #expect(range.lowerBound.timeIntervalSince1970 == 10_000 - 3600)
        let paused = State(state: .paused, progress: 50, remainingMinutes: 30, layer: 0, totalLayers: 0, endsAt: 10_000)
        #expect(paused.timerRange == nil)
        let done = State(state: .printing, progress: 100, remainingMinutes: 0, layer: 0, totalLayers: 0, endsAt: 10_000)
        #expect(done.timerRange == nil)
    }
}

@Suite struct PrintActivityMappingTests {
    @Test func runningStatusMapsToPrinting() throws {
        let status = printer(#"{"gcode_state":"RUNNING","mc_percent":42,"mc_remaining_time":75,"layer_num":120,"total_layer_num":300}"#)
        let state = try #require(State(status: status, now: now))
        #expect(state.state == .printing)
        #expect(state.progress == 42 && state.remainingMinutes == 75)
        #expect(state.layer == 120 && state.totalLayers == 300)
        #expect(state.endsAt == now.timeIntervalSince1970 + 75 * 60)
        #expect(state.hmsSeverity == .none)
        #expect(state.activeNozzle == nil)
    }

    @Test func eachJobStateMaps() {
        func phase(_ raw: String) -> State.Phase? { State(status: printer(#"{"gcode_state":"\#(raw)"}"#), now: now)?.state }
        #expect(phase("PAUSE") == .paused)
        #expect(phase("PREPARE") == .preparing)
        #expect(phase("FINISH") == .finished)
        #expect(phase("FAILED") == .failed)
        #expect(phase("IDLE") == nil)
        #expect(phase("SOMETHING") == nil)
    }

    @Test func finishedShowsFullProgress() throws {
        let state = try #require(State(status: printer(#"{"gcode_state":"FINISH","mc_percent":99,"mc_remaining_time":3}"#), now: now))
        #expect(state.progress == 100 && state.remainingMinutes == 0)
    }

    @Test func outOfRangeValuesAreClamped() throws {
        let state = try #require(State(status: printer(#"{"gcode_state":"RUNNING","mc_percent":140,"mc_remaining_time":-5}"#), now: now))
        #expect(state.progress == 100 && state.remainingMinutes == 0)
    }

    @Test func printErrorMakesAnErrorState() throws {
        let state = try #require(State(status: printer(#"{"gcode_state":"RUNNING","print_error":83886080}"#), now: now))
        #expect(state.state == .error)
        #expect(state.hmsSeverity == .warning)
    }

    @Test func problemSeverityDrivesHMS() throws {
        let status = printer(#"{"gcode_state":"RUNNING"}"#)
        func message(_ severity: HMSMessage.Severity) -> HMSMessage {
            HMSMessage(kind: "hms", code: "1", wikiCode: "1", severity: severity, text: nil)
        }
        #expect(State(status: status, problems: [message(.common)], now: now)?.hmsSeverity == .warning)
        #expect(State(status: status, problems: [message(.common), message(.fatal)], now: now)?.hmsSeverity == .error)
        #expect(State(status: status, problems: [], now: now)?.hmsSeverity == HMSLevelNone)
        // The bridge leaves out muted codes: a raw code it does not report as a problem is no warning.
        let raw = printer(#"{"gcode_state":"RUNNING","hms":[{"attr":117514240,"code":131109}]}"#)
        #expect(State(status: raw, problems: [], now: now)?.hmsSeverity == HMSLevelNone)
    }

    @Test func dualNozzleReportsTheActiveSide() throws {
        // state bits 4-7 hold the active extruder id: 1 -> left.
        let json = #"{"gcode_state":"RUNNING","device":{"extruder":{"state":17,"info":[{"id":0,"temp":0},{"id":1,"temp":0}]}}}"#
        #expect(State(status: printer(json), now: now)?.activeNozzle == .left)
        let right = json.replacing("\"state\":17", with: "\"state\":1")
        #expect(State(status: printer(right), now: now)?.activeNozzle == .right)
    }
}

private let HMSLevelNone = State.HMSLevel.none

@Suite struct LiveActivityDecisionTests {
    private func state(_ phase: State.Phase = .printing, progress: Int = 10, ends: Double = 1000) -> State {
        State(state: phase, progress: progress, remainingMinutes: 10, layer: 1, totalLayers: 9, endsAt: ends)
    }

    @Test func startsOnlyWhileTheAppIsActive() {
        let s = state()
        #expect(LiveActivityAction.decide(next: s, current: nil, hasActivity: false, isAppActive: true) == .start(s))
        #expect(LiveActivityAction.decide(next: s, current: nil, hasActivity: false, isAppActive: false) == .none)
    }

    @Test func updatesOnlyOnMeaningfulChange() {
        let s = state()
        #expect(LiveActivityAction.decide(next: s, current: s, hasActivity: true, isAppActive: true) == .none)
        let drift = state(ends: 1030)
        #expect(LiveActivityAction.decide(next: drift, current: s, hasActivity: true, isAppActive: true) == .none)
        let far = state(ends: 1120)
        #expect(LiveActivityAction.decide(next: far, current: s, hasActivity: true, isAppActive: true) == .update(far))
        let moved = state(progress: 11)
        #expect(LiveActivityAction.decide(next: moved, current: s, hasActivity: true, isAppActive: false) == .update(moved))
    }

    @Test func finishedAndFailedEndWithAFinalState() {
        for phase in [State.Phase.finished, .failed] {
            let s = state(phase)
            #expect(LiveActivityAction.decide(next: s, current: state(), hasActivity: true, isAppActive: true) == .end(s))
            #expect(LiveActivityAction.decide(next: s, current: nil, hasActivity: false, isAppActive: true) == .none)
        }
    }

    @Test func idlePrinterEndsARunningActivity() {
        #expect(LiveActivityAction.decide(next: nil, current: state(), hasActivity: true, isAppActive: true) == .endNow)
        #expect(LiveActivityAction.decide(next: nil, current: nil, hasActivity: false, isAppActive: true) == .none)
    }
}
