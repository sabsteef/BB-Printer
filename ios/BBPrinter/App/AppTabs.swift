import SwiftUI

struct AppTabs: View {
    let session: BridgeSession
    let onUnpair: () async -> Void
    @State private var selection: AppTab = .devices
    @State private var pendingRoute: DeviceRoute?
    @State private var dashboard: DashboardModel
    @State private var liveActivity: LiveActivityController
    @Environment(\.scenePhase) private var scenePhase

    init(session: BridgeSession, onUnpair: @escaping () async -> Void) {
        self.session = session
        self.onUnpair = onUnpair
        _dashboard = State(initialValue: DashboardModel(session: session))
        _liveActivity = State(initialValue: LiveActivityController(session: session))
    }

    var body: some View {
        TabView(selection: $selection) {
            Tab("Models", systemImage: "cube", value: AppTab.models) {
                NavigationStack { ModelsRootView(session: session) }
            }
            Tab("Devices", systemImage: "printer", value: AppTab.devices) {
                NavigationStack { DevicesHomeView(model: dashboard, pendingRoute: $pendingRoute, onUnpair: onUnpair) }
            }
            Tab("Me", systemImage: "person.crop.circle", value: AppTab.me) {
                NavigationStack { MeRootView(session: session, dashboard: dashboard, onUnpair: onUnpair) }
            }
        }
        .tint(Palette.accent.color)
        .task { await dashboard.run() }
        .task { await liveActivity.run() }
        .onChange(of: dashboard.status) { pushToLiveActivity() }
        .onChange(of: scenePhase) { pushToLiveActivity() }
        .onChange(of: session.isTrusted) {
            if session.isTrusted { Task { await liveActivity.registerKnownTokens() } }
        }
        .sheet(isPresented: Binding(get: { session.isPresentingLogin }, set: { session.isPresentingLogin = $0 })) {
            LoginView(session: session)
        }
        .onOpenURL { url in
            guard let tab = AppTab(deepLink: url) else { return }
            selection = tab
            pendingRoute = DeviceRoute(deepLink: url)
        }
    }

    private func pushToLiveActivity() {
        let status = dashboard.status, problems = dashboard.problems, active = scenePhase == .active
        Task { await liveActivity.apply(status: status, problems: problems, isAppActive: active) }
    }
}
