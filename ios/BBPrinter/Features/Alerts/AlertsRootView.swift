import SwiftUI

/// "Machine assistant": active HMS and print_error messages with their follow-up actions.
struct AlertsRootView: View {
    /// Requests go through `session.call`, which builds the current client and routes login errors.
    let session: BridgeSession
    let dashboard: DashboardModel
    @State private var model: AlertsModel
    @State private var confirming: (option: HMSActionOption, message: HMSMessage)?
    @State private var confirmingStop = false

    init(session: BridgeSession, dashboard: DashboardModel) {
        self.session = session
        self.dashboard = dashboard
        _model = State(initialValue: AlertsModel(session: session))
    }

    private var jobState: PrinterStatus.JobState { dashboard.status?.jobState ?? .idle }
    private var available: ControlsAvailability {
        ControlsAvailability(deviceTrusted: dashboard.session.isTrusted, printerOnline: dashboard.printerOnline,
                             hasPendingCommand: model.isBusy, jobState: jobState, hasLightState: false)
    }
    /// Reload when the set of problems or the job state changes (the buttons depend on both).
    private var reloadKey: String { "\(dashboard.status?.problemSignature ?? "-")|\(jobState.title)" }

    var body: some View {
        ScrollView {
            VStack(spacing: Spacing.l) {
                feedbackBanner
                if jobState.isActive { printControls }
                content
            }
            .padding()
            .motionSafe(value: model.messages.map(\.id))
        }
        .navigationTitle("Machine assistant")
        .navigationBarTitleDisplayMode(.inline)
        .background(SettingsColors.page)
        .task(id: reloadKey) { await model.load() }
        .refreshable { await model.load() }
        .confirmationDialog(confirming?.option.title ?? "", isPresented: Binding(get: { confirming != nil }, set: { if !$0 { confirming = nil } }),
                            titleVisibility: .visible, presenting: confirming) { item in
            Button(item.option.title, role: .destructive) {
                Task { await model.perform(item.option, on: item.message) }
            }
        } message: { _ in
            Text("The current print will be aborted. This cannot be undone.")
        }
        .confirmationDialog("Stop print?", isPresented: $confirmingStop, titleVisibility: .visible) {
            Button("Stop print", role: .destructive) { Task { await model.send(.stop) } }
        } message: {
            Text("The current print will be aborted. This cannot be undone.")
        }
    }

    @ViewBuilder private var feedbackBanner: some View {
        switch model.feedback {
        case .sent(let text): StatusBanner(role: .success, message: text)
        case .failed(let text): StatusBanner(role: .error, message: text)
        case nil: EmptyView()
        }
    }

    /// Pause and stop stay one tap away here too, whatever the messages say.
    private var printControls: some View {
        HStack(spacing: Spacing.s) {
            if jobState == .paused {
                tile(String(localized: "Resume"), "play.fill") { Task { await model.send(.resume) } }.disabled(!available.resume)
            } else {
                tile(String(localized: "Pause"), "pause.fill") { Task { await model.send(.pause) } }.disabled(!available.pause)
            }
            ActionTile(title: String(localized: "Stop"), role: .error, action: { confirmingStop = true }) { Image(systemName: "stop.fill") }
                .disabled(!available.stop)
        }
    }

    private func tile(_ title: String, _ symbol: String, action: @escaping () -> Void) -> some View {
        ActionTile(title: title, action: action) { Image(systemName: symbol) }
    }

    @ViewBuilder private var content: some View {
        switch model.phase {
        case .loading:
            ProgressView("Loading messages…").padding(.top, 32)
        case .failed(let reason):
            ContentUnavailableView {
                Label("Cannot load messages", systemImage: "wifi.exclamationmark")
            } description: {
                Text(reason)
            } actions: {
                Button("Try again") { Task { await model.load() } }
            }
        case .loaded where model.messages.isEmpty:
            ContentUnavailableView("No messages", systemImage: "tray",
                                   description: Text("The printer is not reporting any problems right now."))
        case .loaded:
            ForEach(model.messages) { row($0) }
        }
    }

    private func row(_ message: HMSMessage) -> some View {
        let options = HMSActionPolicy.options(for: message, jobState: jobState)
        return VStack(alignment: .leading, spacing: Spacing.s) {
            HMSBanner(problem: message)
            ForEach(options) { option in
                Button(role: option.isDestructive ? .destructive : nil) {
                    if option.isDestructive { confirming = (option, message) } else { Task { await model.perform(option, on: message) } }
                } label: {
                    Label(option.title, systemImage: option.systemImage)
                        .frame(maxWidth: .infinity, minHeight: Size.touchTarget, alignment: .leading)
                }
                .buttonStyle(.bordered)
                .disabled(!dashboard.session.isTrusted || !dashboard.printerOnline || model.isBusy)
            }
            if !options.isEmpty, !dashboard.session.isTrusted {
                Button("Sign in to control the printer.") { dashboard.session.requestLogin() }
                    .font(Typography.meta)
                    .frame(minHeight: Size.touchTarget)
            }
        }
    }
}
