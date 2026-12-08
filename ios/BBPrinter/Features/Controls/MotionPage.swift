import SwiftUI

/// Full XYZ page: live camera on top, round toolhead pad on the left and the heatbed column on the right.
/// Only usable while the printer is idle; the bridge enforces the same rules and the 500 ms gap between moves.
struct MotionPage: View {
    let dashboard: DashboardModel
    let status: PrinterStatus
    @State private var controls: ControlsModel
    @State private var confirmingHome = false
    @State private var pendingBedMove: BedMove?

    init(dashboard: DashboardModel, status: PrinterStatus, controls: ControlsModel? = nil) {
        self.dashboard = dashboard
        self.status = status
        _controls = State(initialValue: controls ?? ControlsModel(session: dashboard.session))
    }

    private var state: MotionState { MotionState(status: status, access: dashboard.controlAccess(for: status)) }

    var body: some View {
        ScrollView {
            VStack(spacing: Spacing.l) {
                CameraView(client: dashboard.client, status: status, cornerRadius: 0)
                MotionPadSection(state: state, isBusy: controls.isBusy, outcome: controls.outcome,
                                 send: send, requestHome: { confirmingHome = true }, requestBedMove: { pendingBedMove = $0 })
                    .padding(.horizontal, Spacing.l)
            }
        }
        .background(Palette.surface.color.ignoresSafeArea())
        .navigationTitle("XYZ")
        .navigationBarTitleDisplayMode(.inline)
        .confirmationDialog("Is the build plate empty?", isPresented: $confirmingHome, titleVisibility: .visible) {
            Button("Plate is empty, home") { send(ControlAction.Home(plateClear: true)) }
        } message: {
            Text("The toolhead moves down to the bed.")
        }
        .confirmationDialog("Move bed up 10 mm?", isPresented: Binding(get: { pendingBedMove != nil },
                                                                     set: { if !$0 { pendingBedMove = nil } }),
                            titleVisibility: .visible) {
            Button("Plate is empty, move bed up") {
                if let move = pendingBedMove { send(move.action(plateClear: true)) }
                pendingBedMove = nil
            }
        } message: {
            Text("Check that the build plate is empty.")
        }
        .onAppear { controls.clearOutcome() }
    }

    private func send(_ action: any BridgeAction) { Task { await controls.send(action) } }
}

/// Pad and bed column, free of navigation and camera so it renders in tests.
struct MotionPadSection: View {
    let state: MotionState
    let isBusy: Bool
    let outcome: ControlsModel.Outcome?
    let send: (any BridgeAction) -> Void
    let requestHome: () -> Void
    let requestBedMove: (BedMove) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: Spacing.l) {
            HStack(alignment: .top, spacing: Spacing.l) {
                VStack(spacing: Spacing.m) {
                    Text("Toolhead").font(.footnote).foregroundStyle(.secondary)
                    MotionPadView(jogEnabled: state.jogEnabled && !isBusy, homeEnabled: state.homeEnabled && !isBusy,
                                  onJog: { send(ControlAction.Jog($0.axis, $0.direction, step: $0.step)) }, onHome: requestHome)
                        .frame(maxWidth: 230)
                }
                .frame(maxWidth: .infinity)
                VStack(spacing: Spacing.m) {
                    Text("Heated bed").font(.footnote).foregroundStyle(.secondary)
                    bedColumn
                }
                .frame(width: 100)
            }
            ControlOutcomeBanner(outcome: outcome)
            (state.reason.map { Text(verbatim: $0) }
                ?? Text("Inner ring 1 mm, outer ring 10 mm. The house in the middle homes all axes."))
                .font(.footnote).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
        }
    }

    /// Up 10 / up 1 / down 1 / down 10: outer two white, inner two grey, one shared radius and shadow.
    private var bedColumn: some View {
        VStack(spacing: 0) {
            ForEach(Array([BedMove.up10, .up1, .down1, .down10].enumerated()), id: \.element.id) { index, move in
                Button {
                    if move.needsConfirmation { requestBedMove(move) } else { send(move.action()) }
                } label: {
                    HStack(spacing: Spacing.xs) {
                        Image(systemName: index < 2 ? "arrow.up.to.line" : "arrow.down.to.line")
                        Text(verbatim: move.step.formatted())
                    }
                    .font(.title3)
                    .frame(maxWidth: .infinity, minHeight: 48)
                    .background(index == 1 || index == 2 ? Palette.fill.color : Palette.surface.color)
                }
                .buttonStyle(.plain)
                .disabled(!state.jogEnabled || isBusy)
                .accessibilityLabel(move.accessibilityTitle)
            }
        }
        .clipShape(.rect(cornerRadius: Radius.tile))
        .shadow(color: .black.opacity(0.1), radius: 6, y: 2)
        .opacity(state.jogEnabled ? 1 : 0.4)
    }
}
