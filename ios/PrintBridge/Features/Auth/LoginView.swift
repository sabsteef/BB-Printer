import AuthenticationServices
import SwiftUI

/// One-time control login, shown after pairing and whenever the bridge stops trusting this device.
/// Viewing works without it, so the sheet can be dismissed with "Later".
struct LoginView: View {
    let session: BridgeSession
    @Environment(\.dismiss) private var dismiss
    @Environment(\.webAuthenticationSession) private var webAuthentication
    @State private var username = ""
    @State private var password = ""
    @State private var isBusy = false
    @State private var error: String?
    @FocusState private var focus: Field?

    private enum Field { case username, password }

    private var canSubmit: Bool { !username.isEmpty && !password.isEmpty && !isBusy }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    VStack(alignment: .leading, spacing: Spacing.s) {
                        Image(systemName: "lock.open.display")
                            .font(.largeTitle)
                            .foregroundStyle(.tint)
                            .accessibilityHidden(true)
                        Text("Sign in to control the printer.")
                            .font(.title2.weight(.bold))
                            .accessibilityAddTraits(.isHeader)
                        Text("You sign in once on this device. After that this device may control the printer; viewing also works without signing in.")
                            .font(Typography.body)
                            .foregroundStyle(.secondary)
                    }
                    .padding(.vertical, Spacing.s)
                }
                if let notice = session.loginNotice {
                    Section { StatusBanner(role: .warning, message: notice) }
                }
                if let storage = session.storageError {
                    Section { StatusBanner(role: .error, message: storage) }
                }
                Section("Password") {
                    TextField("Username", text: $username)
                        .textContentType(.username)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .focused($focus, equals: .username)
                        .submitLabel(.next)
                        .onSubmit { focus = .password }
                    SecureField("Password", text: $password)
                        .textContentType(.password)
                        .focused($focus, equals: .password)
                        .submitLabel(.go)
                        .onSubmit { if canSubmit { Task { await signIn() } } }
                    Button {
                        Task { await signIn() }
                    } label: {
                        HStack {
                            Text("Sign in")
                            Spacer()
                            if isBusy { ProgressView() }
                        }
                        .frame(minHeight: Size.touchTarget)
                    }
                    .disabled(!canSubmit)
                }
                if session.supportsSSO {
                    Section("Single sign-on") {
                        Button {
                            Task { await signInWithSSO() }
                        } label: {
                            Label("Sign in with SSO", systemImage: "person.badge.key")
                                .frame(minHeight: Size.touchTarget, alignment: .leading)
                        }
                        .disabled(isBusy)
                    }
                }
                if let error {
                    Section { StatusBanner(role: .error, message: error) }
                }
            }
            .navigationTitle("Sign in")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Later") { dismiss() }
                }
            }
        }
        .interactiveDismissDisabled(isBusy)
        .onAppear { announce(session.loginNotice) }
        .onChange(of: session.loginNotice) { _, notice in announce(notice) }
        .onChange(of: session.storageError) { _, message in announce(message) }
        .onChange(of: error) { _, message in announce(message) }
    }

    /// Banners appear without focus moving, so VoiceOver would not read them on its own.
    private func announce(_ message: String?) {
        guard let message else { return }
        AccessibilityNotification.Announcement(message).post()
    }

    private func signIn() async {
        await run { try await session.login(username: username, password: password) }
    }

    private func signInWithSSO() async {
        await run {
            _ = try await session.loginWithSSO { url in
                // Ephemeral: no lingering SSO cookies; login happens once per device.
                try await webAuthentication.authenticate(using: url, callback: .customScheme("printbridge"),
                                                         preferredBrowserSession: .ephemeral,
                                                         additionalHeaderFields: [:])
            }
        }
    }

    private func run(_ work: () async throws -> Void) async {
        isBusy = true
        error = nil
        defer { isBusy = false }
        do {
            try await work()
            password = ""
        } catch {
            password = ""
            self.error = error.localizedDescription
        }
    }
}
