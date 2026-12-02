import Foundation
import Testing
@testable import PrintBridge

@Suite struct DashboardLogicTests {
    // MARK: camera

    @Test func liveNeedsARecentFrame() {
        #expect(CameraDisplay.isLive(lastFrameAge: .milliseconds(200)))
        #expect(CameraDisplay.isLive(lastFrameAge: .seconds(3)))
        #expect(!CameraDisplay.isLive(lastFrameAge: .seconds(4)))
        #expect(!CameraDisplay.isLive(lastFrameAge: nil))
    }

    @Test func displayDecision() {
        func decide(live: Bool = false, failed: Bool = false, gone: Bool = false, still: Bool = false) -> CameraDisplay {
            CameraDisplay.decide(isLive: live, streamFailed: failed, snapshotUnavailable: gone, hasStill: still)
        }
        #expect(decide(live: true, failed: true, gone: true) == .live)
        #expect(decide() == .loading)
        #expect(decide(still: true) == .loading)
        #expect(decide(failed: true, still: true) == .stillOnly)
        #expect(decide(failed: true) == .unavailable)
        #expect(decide(gone: true, still: true) == .unavailable)
    }

    @Test func notFoundAndServiceUnavailableMeanUnavailable() {
        #expect(CameraDisplay.isUnavailable(BridgeError.notFound))
        #expect(CameraDisplay.isUnavailable(BridgeError.server(status: 503, message: "x")))
        #expect(!CameraDisplay.isUnavailable(BridgeError.server(status: 500, message: "x")))
        #expect(!CameraDisplay.isUnavailable(BridgeError.unauthorized))
        #expect(!CameraDisplay.isUnavailable(URLError(.timedOut)))
    }

    @Test func unavailableLabelIsDutch() {
        #expect(CameraDisplay.unavailable.label == "Camera unavailable")
    }

    // MARK: controls

    typealias JobState = PrinterStatus.JobState

    private func controls(trusted: Bool = true, online: Bool = true, pending: Bool = false,
                          job: JobState, light: Bool = true) -> ControlsAvailability {
        ControlsAvailability(deviceTrusted: trusted, printerOnline: online, hasPendingCommand: pending,
                             jobState: job, hasLightState: light)
    }

    @Test func runningEnablesEverythingButResume() {
        let c = controls(job: .running)
        #expect(c.light && c.speed && c.pause && c.stop && !c.resume)
    }

    @Test func pausedEnablesResumeAndStopOnly() {
        let c = controls(job: .paused)
        #expect(c.resume && c.stop && c.light)
        #expect(!c.pause && !c.speed)
    }

    @Test func preparingAllowsStopOnly() {
        let c = controls(job: .preparing)
        #expect(c.stop && !c.pause && !c.resume && !c.speed)
    }

    @Test(arguments: [JobState.idle, .finished, .failed, .other("X")])
    func inactiveJobsDisableJobControls(job: JobState) {
        let c = controls(job: job)
        #expect(!c.stop && !c.pause && !c.resume && !c.speed)
        #expect(c.light)
    }

    @Test(arguments: [JobState.idle, .preparing, .running, .paused, .finished, .failed])
    func offlineOrUntrustedDisablesEverything(job: JobState) {
        for c in [controls(online: false, job: job), controls(trusted: false, job: job)] {
            #expect(!c.light && !c.speed && !c.pause && !c.resume && !c.stop)
        }
    }

    @Test func pendingCommandNeverDisablesPauseOrStop() {
        let running = controls(pending: true, job: .running)
        #expect(running.pause && running.stop && !running.light && !running.speed)
        let paused = controls(pending: true, job: .paused)
        #expect(paused.stop && !paused.resume)
    }

    @Test func lightNeedsReportedLightState() {
        #expect(!controls(job: .running, light: false).light)
    }

    // MARK: problems

    @Test func problemsSortMostSevereFirst() {
        func msg(_ code: String, _ severity: HMSMessage.Severity) -> HMSMessage {
            HMSMessage(kind: "hms", code: code, wikiCode: code, severity: severity, text: nil)
        }
        let input = [msg("a", .info), msg("b", .unknown), msg("c", .fatal), msg("d", .common), msg("e", .serious)]
        #expect(ProblemsCard.sorted(input).map(\.code) == ["c", "e", "d", "a", "b"])
        #expect(ProblemsCard.sorted([]).isEmpty)
    }
}
