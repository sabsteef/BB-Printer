import SwiftUI

/// Light-tinted banner with status symbol; the base of the HMS banner and the connection notice.
struct StatusBanner<Detail: View>: View {
    let role: StatusRole
    let message: String
    @ViewBuilder var detail: Detail

    var body: some View {
        HStack(alignment: .top, spacing: Spacing.m) {
            Image(systemName: role.symbol)
                .font(.title3)
                .foregroundStyle(role.foreground)
                .accessibilityLabel(role.spokenLevel ?? "")
                .accessibilityHidden(role.spokenLevel == nil)
            VStack(alignment: .leading, spacing: Spacing.xs) {
                Text(LocalizedStringKey(message))
                    .font(Typography.body)
                    .foregroundStyle(.primary)
                detail
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(Spacing.m)
        .cardBackground(role: role, radius: Radius.banner)
        .accessibilityElement(children: .combine)
    }
}

extension StatusBanner where Detail == EmptyView {
    init(role: StatusRole, message: String) {
        self.init(role: role, message: message) { EmptyView() }
    }
}

/// HMS banner: level chip + message + code grouped in fours.
struct HMSBanner: View {
    let problem: HMSMessage

    private var role: StatusRole { StatusRole(severity: problem.severity) }
    private var text: String {
        problem.text.flatMap { $0.isEmpty ? nil : $0 } ?? String(localized: "No description available for this code.")
    }

    var body: some View {
        StatusBanner(role: role, message: text) {
            HStack(spacing: Spacing.s) {
                StatusChip(role: role, text: problem.severity.levelName)
                Text(HMSCodeFormat.grouped(problem.wikiCode))
                    .font(Typography.code)
                    .foregroundStyle(.secondary)
                    .textSelection(.enabled)
            }
        }
        .accessibilityElement(children: .combine)
        .accessibilityLabel(String(localized: "\(problem.severity.levelName): \(text), code \(problem.wikiCode)"))
    }
}
