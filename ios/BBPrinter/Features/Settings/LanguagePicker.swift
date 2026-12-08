import SwiftUI

/// English or Dutch for the app and the texts the bridge sends (printer messages, ntfy). English is the default.
struct LanguagePicker: View {
    @AppStorage(AppLanguage.storageKey) private var stored = "en"

    var body: some View {
        Picker("Language", selection: Binding(get: { AppLanguage.code(stored: stored) }, set: { AppLanguage.choose($0) })) {
            Text(verbatim: "English").tag("en")
            Text(verbatim: "Nederlands").tag("nl")
        }
        .frame(minHeight: Size.touchTarget)
        if AppLanguage.code(stored: stored) != AppLanguage.shown {
            Text("Close the app and open it again to switch the language.")
                .font(Typography.meta)
                .foregroundStyle(.secondary)
        }
    }
}
