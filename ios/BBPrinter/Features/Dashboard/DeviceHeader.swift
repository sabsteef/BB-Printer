import SwiftUI

/// What the status line under the printer name says. Pure, so it is unit-tested.
nonisolated struct DeviceHeaderStatus: Equatable, Sendable {
    enum Tone: Equatable, Sendable { case online, offline, busy }
    let text: String
    let tone: Tone

    init(connection: DashboardModel.Connection, printerOnline: Bool, jobState: PrinterStatus.JobState?) {
        switch connection {
        case .connecting:
            self.init(text: String(localized: "Connecting…"), tone: .offline)
        case .offline:
            self.init(text: String(localized: "Offline"), tone: .offline)
        case .live where !printerOnline:
            self.init(text: String(localized: "Printer offline"), tone: .offline)
        case .live:
            switch jobState {
            case .running?, .preparing?: self.init(text: String(localized: "Busy"), tone: .busy)
            case .paused?: self.init(text: String(localized: "Paused"), tone: .busy)
            default: self.init(text: String(localized: "Online"), tone: .online)
            }
        }
    }

    private init(text: String, tone: Tone) {
        self.text = text
        self.tone = tone
    }
}

/// Printer name with ▾ (device switcher: one printer for now), status dot and the gear button.
struct DeviceHeader: View {
    let name: String
    let status: DeviceHeaderStatus
    let onSettings: () -> Void

    private var dot: Color {
        switch status.tone {
        case .online: Palette.accent.color
        case .offline: Color.secondary
        case .busy: Palette.heating.color
        }
    }

    var body: some View {
        HStack(alignment: .top) {
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 4) {
                    Text(name).font(.title3.weight(.bold))
                    Image(systemName: "arrowtriangle.down.fill").font(.system(size: 8)).foregroundStyle(.secondary)
                        .accessibilityHidden(true)
                }
                HStack(spacing: 5) {
                    Circle().fill(dot).frame(width: 7, height: 7).accessibilityHidden(true)
                    Text(status.text).font(.caption).foregroundStyle(status.tone == .busy ? dot : .secondary)
                }
            }
            .accessibilityElement(children: .combine)
            Spacer()
            Button(action: onSettings) {
                Image(systemName: "gearshape").font(.title3).foregroundStyle(.primary)
                    .frame(width: Size.touchTarget, height: Size.touchTarget)
            }
            .accessibilityLabel("Printer settings")
        }
        .padding(.horizontal, Spacing.l)
    }
}
