import SwiftUI

/// The printer's active HMS messages and print error, most severe first.
struct ProblemsCard: View {
    let problems: [HMSMessage]

    static func sorted(_ problems: [HMSMessage]) -> [HMSMessage] {
        problems.sorted { $0.severity.rank < $1.severity.rank }
    }

    var body: some View {
        VStack(spacing: Spacing.s) {
            ForEach(Self.sorted(problems)) { HMSBanner(problem: $0) }
        }
    }
}
