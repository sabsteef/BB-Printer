import SwiftUI

/// Progress bar that keeps moving between pushes: while printing it follows the end time through
/// `ProgressView(timerInterval:)`; otherwise it shows the last known percentage.
struct PrintProgressBar: View {
    let state: PrintActivityAttributes.ContentState

    var body: some View {
        Group {
            if let range = state.timerRange, range.upperBound > .now {
                ProgressView(timerInterval: range, countsDown: false) { EmptyView() } currentValueLabel: { EmptyView() }
            } else {
                ProgressView(value: Double(state.progress), total: 100)
            }
        }
        .tint(state.state.tint)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Progress")
        .accessibilityValue("\(state.progress) percent")
    }
}

/// Remaining time: a live countdown while printing, fixed text otherwise.
struct RemainingLabel: View {
    let state: PrintActivityAttributes.ContentState

    var body: some View {
        if state.state == .printing, state.endDate > .now {
            Text(timerInterval: Date.now...state.endDate, pauseTime: nil, countsDown: true, showsHours: true)
                .monospacedDigit()
        } else {
            Text(state.remainingText)
        }
    }
}

/// Small circular progress for the minimal Dynamic Island.
struct ProgressRing: View {
    let state: PrintActivityAttributes.ContentState

    var body: some View {
        ZStack {
            Circle().stroke(.quaternary, lineWidth: 3)
            Circle()
                .trim(from: 0, to: Double(state.progress) / 100)
                .stroke(state.state.tint, style: StrokeStyle(lineWidth: 3, lineCap: .round))
                .rotationEffect(.degrees(-90))
            Image(systemName: state.state.symbol).font(.system(size: 8)).foregroundStyle(state.state.tint)
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(state.spokenSummary)
    }
}
