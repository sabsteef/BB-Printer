import SwiftUI

/// The Me tab: account card, quick links, collections, library and settings.
struct MeRootView: View {
    let session: BridgeSession
    let dashboard: DashboardModel
    let onUnpair: () async -> Void

    init(session: BridgeSession, dashboard: DashboardModel, onUnpair: @escaping () async -> Void) {
        self.session = session
        self.dashboard = dashboard
        self.onUnpair = onUnpair
    }

    private var host: String { session.config.baseURL.host() ?? session.config.baseURL.absoluteString }

    var body: some View {
        SettingsPage {
            profileCard
            quickRow
            SettingsGroup {
                SettingsLink(title: "Collections and likes", symbol: "heart") { FavoritesDestination(session: session) }
            }
            SettingsGroup {
                SettingsLink(title: "Settings", symbol: "gearshape") { SettingsView(session: session, onUnpair: onUnpair) }
            }
        }
        .navigationTitle("Me")
        .navigationBarTitleDisplayMode(.inline)
        .environment(\.unpairAction, onUnpair)
    }

    private var profileCard: some View {
        NavigationLink { SettingsView(session: session, onUnpair: onUnpair) } label: {
            HStack(spacing: Spacing.l) {
                Image(systemName: "person.crop.circle.fill").resizable().scaledToFit().frame(width: 56, height: 56)
                    .foregroundStyle(Color.accentColor).accessibilityHidden(true)
                VStack(alignment: .leading, spacing: Spacing.xs) {
                    Text(verbatim: "BB-Printer").font(.title2.weight(.bold))
                    Text(host).font(Typography.meta).foregroundStyle(.secondary).lineLimit(1)
                    (session.isTrusted ? Text("This device can control") : Text("View only, not logged in"))
                        .font(Typography.meta).foregroundStyle(.secondary)
                }
                Spacer(minLength: Spacing.s)
                Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(.tertiary).accessibilityHidden(true)
            }
            .padding(Spacing.l)
            .frame(maxWidth: .infinity)
            .background(SettingsColors.card, in: .rect(cornerRadius: Radius.tile))
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .combine)
        .accessibilityHint("Opens account and settings")
    }

    /// Print queue and browsing history are hidden until something exists to open behind them.
    private var quickRow: some View {
        HStack(spacing: 0) {
            NavigationLink { HistoryView(session: session) } label: {
                VStack(spacing: Spacing.xs) {
                    Image(systemName: "clock.arrow.circlepath").font(.title3).accessibilityHidden(true)
                    Text("Print history").font(Typography.tileLabel)
                }
                .frame(maxWidth: .infinity, minHeight: 64)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
        }
        .padding(.horizontal, Spacing.s)
        .background(SettingsColors.card, in: .rect(cornerRadius: Radius.tile))
    }
}

/// Builds the favourites screen the same way the Models tab does.
private struct FavoritesDestination: View {
    let session: BridgeSession
    @State private var loader: ModelImageLoader
    @State private var files: FilesModel

    init(session: BridgeSession) {
        self.session = session
        let gateway = SessionModelsGateway(session: session)
        _loader = State(initialValue: ModelImageLoader(gateway: gateway))
        _files = State(initialValue: FilesModel(gateway: SessionFilesGateway(session: session)))
    }

    var body: some View {
        ModelsFavoritesView(model: ModelsFavoritesModel(gateway: SessionModelsGateway(session: session)), session: session, files: files)
            .environment(\.modelImageLoader, loader)
    }
}
