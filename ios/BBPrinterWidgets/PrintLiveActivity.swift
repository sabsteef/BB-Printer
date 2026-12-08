import ActivityKit
import SwiftUI
import WidgetKit

struct PrintLiveActivity: Widget {
    var body: some WidgetConfiguration {
        ActivityConfiguration(for: PrintActivityAttributes.self) { context in
            LockScreenView(attributes: context.attributes, state: context.state)
                .padding(16)
                .activityBackgroundTint(nil)
        } dynamicIsland: { context in
            let state = context.state
            return DynamicIsland {
                DynamicIslandExpandedRegion(.leading) {
                    HStack(spacing: 6) {
                        PrinterGlyph().frame(width: 22, height: 22).foregroundStyle(state.state.tint)
                        Text("\(state.progress)%").font(.title3.bold().monospacedDigit())
                    }
                }
                DynamicIslandExpandedRegion(.trailing) {
                    VStack(alignment: .trailing, spacing: 2) {
                        Label(state.state.title, systemImage: state.state.symbol)
                            .font(.caption.bold()).foregroundStyle(state.state.tint)
                        if state.state == .printing || state.state == .paused { RemainingLabel(state: state).font(.caption) }
                    }
                }
                DynamicIslandExpandedRegion(.center) {
                    Text(context.attributes.jobName).font(.subheadline.bold()).lineLimit(1)
                }
                DynamicIslandExpandedRegion(.bottom) {
                    VStack(alignment: .leading, spacing: 6) {
                        PrintProgressBar(state: state)
                        DetailsRow(state: state)
                    }
                }
            } compactLeading: {
                PrinterGlyph().frame(width: 18, height: 18).foregroundStyle(state.state.tint)
            } compactTrailing: {
                Text("\(state.progress)%").font(.caption.bold().monospacedDigit()).foregroundStyle(state.state.tint)
            } minimal: {
                ProgressRing(state: state)
            }
            .keylineTint(state.state.tint)
        }
    }
}

struct LockScreenView: View {
    let attributes: PrintActivityAttributes
    let state: PrintActivityAttributes.ContentState

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 10) {
                PrinterGlyph().frame(width: 28, height: 28).foregroundStyle(state.state.tint)
                VStack(alignment: .leading, spacing: 2) {
                    Text(attributes.jobName).font(.headline).lineLimit(1)
                    Label(state.state.title, systemImage: state.state.symbol)
                        .font(.caption.bold()).foregroundStyle(state.state.tint)
                }
                Spacer(minLength: 8)
                Text("\(state.progress)%").font(.title.bold().monospacedDigit())
            }
            PrintProgressBar(state: state)
            DetailsRow(state: state)
        }
        .accessibilityElement(children: .combine)
    }
}

/// Remaining time, layer count and the HMS indicator.
struct DetailsRow: View {
    let state: PrintActivityAttributes.ContentState

    var body: some View {
        HStack(spacing: 12) {
            if state.state == .printing || state.state == .paused {
                Label { HStack(spacing: 4) { Text("Left"); RemainingLabel(state: state) } } icon: { Image(systemName: "clock") }
            }
            if let layer = state.layerText { Label(layer, systemImage: "square.3.layers.3d") }
            Spacer(minLength: 0)
            if let hms = state.hmsText {
                Label(hms, systemImage: "exclamationmark.triangle.fill").foregroundStyle(state.hmsTint)
            }
        }
        .font(.caption)
        .labelStyle(.titleAndIcon)
        .lineLimit(1)
    }
}
