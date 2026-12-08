import SwiftUI

@main
struct BBPrinterApp: App {
    init() { AppLanguage.apply() }

    var body: some Scene {
        WindowGroup {
            RootView()
        }
    }
}
