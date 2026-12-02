import SwiftUI

struct RootView: View {
    @State private var unpairNotice: String?
    @State private var session: BridgeSession? = KeychainStore.load().map { BridgeSession(config: $0) }

    var body: some View {
        if let session {
            AppTabs(session: session) {
                unpairNotice = await session.unpair()
                self.session = nil
            }
            .id(session.config.baseURL)
        } else {
            PairingView(notice: unpairNotice) { config in
                unpairNotice = nil
                let session = BridgeSession(config: config)
                session.requestLogin() // log in once, right after pairing
                self.session = session
            }
        }
    }
}
