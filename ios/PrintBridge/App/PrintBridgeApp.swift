import SwiftUI

@main
struct PrintBridgeApp: App {
    init() { AppLanguage.apply() }

    var body: some Scene {
        WindowGroup {
            RootView()
        }
    }
}
