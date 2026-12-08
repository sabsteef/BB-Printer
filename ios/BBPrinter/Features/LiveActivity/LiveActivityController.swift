@preconcurrency import ActivityKit
import Foundation

/// Owns the print Live Activity: keeps the bridge informed about push tokens, and starts, updates and
/// ends a local activity from the live snapshots while the app is open. When the app is closed the bridge
/// takes over with APNs pushes.
@MainActor
final class LiveActivityController {
    static let printerName = "H2D"

    private let registrar: LiveActivityRegistrar
    private var activity: Activity<PrintActivityAttributes>?
    private var lastState: PrintActivityAttributes.ContentState?
    private var startToken: Data?
    private var updateTokens: [String: Data] = [:]
    private var tokenTasks: [String: Task<Void, Never>] = [:]

    init(session: BridgeSession) {
        registrar = LiveActivityRegistrar(session: session)
    }

    /// Lives as long as the calling task: observes the push-to-start token and activities started by pushes.
    func run() async {
        adoptRunningActivity()
        await withTaskGroup(of: Void.self) { group in
            group.addTask { await self.observeStartToken() }
            group.addTask { await self.observeNewActivities() }
        }
    }

    /// Registers whatever tokens are known; called after a (re)login, when earlier attempts were skipped.
    func registerKnownTokens() async {
        if let startToken { await registrar.register(kind: "start", token: startToken) }
        for (id, token) in updateTokens { await registrar.register(kind: "update", token: token, activityID: id) }
    }

    /// Feed every new snapshot here.
    func apply(status: PrinterStatus?, problems: [HMSMessage], isAppActive: Bool) async {
        dropEndedActivity()
        // No snapshot yet (app just launched or offline) says nothing about the printer: leave things be.
        guard let status else { return }
        let next = PrintActivityAttributes.ContentState(status: status, problems: problems)
        let action = LiveActivityAction.decide(next: next, current: lastState,
                                               hasActivity: activity != nil, isAppActive: isAppActive)
        switch action {
        case .none: break
        case .start(let state): start(state, jobName: status.jobName)
        case .update(let state):
            lastState = state
            await activity?.update(ActivityContent(state: state, staleDate: nil))
        case .end(let state):
            await finish(with: state)
        case .endNow:
            await finish(with: nil)
        }
    }

    /// The bridge (or the system) may have ended the activity behind our back.
    private func dropEndedActivity() {
        guard let current = activity, current.activityState != .active else { return }
        tokenTasks.removeValue(forKey: current.id)?.cancel()
        updateTokens.removeValue(forKey: current.id)
        activity = nil
        lastState = nil
    }

    private func start(_ state: PrintActivityAttributes.ContentState, jobName: String?) {
        guard ActivityAuthorizationInfo().areActivitiesEnabled else { return }
        let attributes = PrintActivityAttributes(printerName: DeviceName.current, jobName: jobName ?? String(localized: "Print job"))
        do {
            let started = try Activity.request(attributes: attributes,
                                               content: ActivityContent(state: state, staleDate: nil),
                                               pushType: .token)
            activity = started
            lastState = state
            observeUpdateToken(of: started)
        } catch {
            // Not allowed right now (e.g. too many activities); the next snapshot tries again.
        }
    }

    private func finish(with state: PrintActivityAttributes.ContentState?) async {
        guard let current = activity else { return }
        activity = nil
        lastState = nil
        let id = current.id
        tokenTasks.removeValue(forKey: id)?.cancel()
        updateTokens.removeValue(forKey: id)
        if let state {
            await current.end(ActivityContent(state: state, staleDate: nil),
                              dismissalPolicy: .after(.now.addingTimeInterval(15 * 60)))
        } else {
            await current.end(nil, dismissalPolicy: .immediate)
        }
        await registrar.unregister(activityID: id)
    }

    private func adoptRunningActivity() {
        guard activity == nil,
              let running = Activity<PrintActivityAttributes>.activities.first(where: { $0.activityState == .active })
        else { return }
        track(running)
    }

    private func track(_ running: Activity<PrintActivityAttributes>) {
        activity = running
        lastState = running.content.state
        observeUpdateToken(of: running)
    }

    private func observeStartToken() async {
        for await token in Activity<PrintActivityAttributes>.pushToStartTokenUpdates {
            startToken = token
            await registrar.register(kind: "start", token: token)
        }
    }

    /// A push-to-start from the bridge creates an activity without this app instance asking for it.
    private func observeNewActivities() async {
        for await started in Activity<PrintActivityAttributes>.activityUpdates {
            guard activity == nil || activity?.id == started.id else { continue }
            if activity == nil { track(started) }
        }
    }

    private func observeUpdateToken(of running: Activity<PrintActivityAttributes>) {
        tokenTasks[running.id]?.cancel()
        let id = running.id
        tokenTasks[id] = Task { [weak self] in
            for await token in running.pushTokenUpdates {
                guard let self else { return }
                self.updateTokens[id] = token
                await self.registrar.register(kind: "update", token: token, activityID: id)
            }
        }
    }
}
