import SwiftUI

/// Result of the last control action inside a sheet: refusal reason or the bridge's warning.
struct ControlOutcomeBanner: View {
    let outcome: ControlsModel.Outcome?

    var body: some View {
        switch outcome {
        case .failed(let message): StatusBanner(role: .error, message: message)
        case .sent(let warning?): StatusBanner(role: .warning, message: warning)
        case .sent(nil): StatusBanner(role: .success, message: String(localized: "Sent to the printer."))
        case nil: EmptyView()
        }
    }
}
