import SwiftUI

struct RootView: View {
    /// Set once the wizard is finished on this install. App data goes with the app, the Keychain does not: a
    /// pairing left from a deleted app is therefore offered in the wizard instead of being used silently.
    static let setupCompleteKey = "setupComplete"

    @AppStorage(RootView.setupCompleteKey) private var setupComplete = false
    @State private var session: BridgeSession?
    @State private var setup: SetupModel

    init() {
        let stored = KeychainStore.load()
        let done = UserDefaults.standard.bool(forKey: Self.setupCompleteKey)
        _session = State(initialValue: done ? stored.map { BridgeSession(config: $0) } : nil)
        _setup = State(initialValue: SetupModel(found: stored))
    }

    var body: some View {
        if setupComplete, let session {
            AppTabs(session: session) {
                let notice = await session.unpair()
                setup = SetupModel(found: KeychainStore.load(), notice: notice)
                self.session = nil
                setupComplete = false
            }
            .id(session.config.baseURL)
        } else {
            SetupWizardView(model: setup) { session in
                self.session = session
                setupComplete = true
            }
            .id(ObjectIdentifier(setup))
        }
    }
}
