import SwiftUI

/// When the camera starts by itself. Read by the camera card through `@AppStorage("liveviewAutoplay")`.
enum LiveviewAutoplay: String, CaseIterable, Identifiable {
    case any, wifi, off
    static let storageKey = "liveviewAutoplay"
    var id: String { rawValue }
    var title: String {
        switch self {
        case .any: String(localized: "Autoplay on any network")
        case .wifi: String(localized: "Autoplay on Wi-Fi only")
        case .off: String(localized: "Autoplay off")
        }
    }
}

struct LiveviewSettingsView: View {
    @AppStorage(LiveviewAutoplay.storageKey) private var raw = LiveviewAutoplay.wifi.rawValue
    let dashboard: DashboardModel
    @State private var camera: CameraSettingsModel

    init(dashboard: DashboardModel) {
        self.init(dashboard: dashboard, camera: CameraSettingsModel(gateway: SessionExtrasGateway(session: dashboard.session)))
    }

    init(dashboard: DashboardModel, camera: CameraSettingsModel) {
        self.dashboard = dashboard
        _camera = State(initialValue: camera)
    }

    private var selection: LiveviewAutoplay { LiveviewAutoplay(rawValue: raw) ?? .wifi }

    var body: some View {
        SettingsPage {
            cameraGroups
            SettingsGroup(footer: String(localized: "With autoplay off the camera only starts when you tap it. This saves mobile data.")) {
                ForEach(LiveviewAutoplay.allCases) { option in
                    Button { raw = option.rawValue } label: {
                        HStack {
                            Text(option.title).font(.body).foregroundStyle(.primary)
                            Spacer(minLength: Spacing.s)
                            if option == selection {
                                Image(systemName: "checkmark").font(.body.weight(.semibold)).foregroundStyle(Color.accentColor)
                                    .accessibilityHidden(true)
                            }
                        }
                        .padding(.horizontal, Spacing.l)
                        .frame(minHeight: 52)
                        .contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                    .accessibilityAddTraits(option == selection ? .isSelected : [])
                }
            }
        }
        .navigationTitle("Liveview settings")
        .navigationBarTitleDisplayMode(.inline)
        .task { await camera.load() }
        .alert("Command failed", isPresented: Binding(get: { camera.message != nil }, set: { if !$0 { camera.message = nil } })) {
            Button("OK", role: .cancel) {}
        } message: {
            Text(camera.message ?? "")
        }
    }

    private var resolutionBinding: Binding<String> {
        Binding<String>(get: { camera.settings.resolution ?? "" }, set: { (value: String) in
            Task { await camera.apply(CameraChange.resolution(value)) }
        })
    }

    private var cameraBinding: Binding<Int> {
        Binding<Int>(get: { camera.settings.currentCamera ?? -1 }, set: { (value: Int) in
            Task { await camera.apply(CameraChange.camera(value)) }
        })
    }

    /// Printer-side camera settings. Hidden until the report shows something to change (LIVE).
    @ViewBuilder private var cameraGroups: some View {
        let s = camera.settings
        let disabled = camera.isSending || !dashboard.printerOnline
        if camera.phase == .loaded, s.canChooseResolution || s.canChooseCamera {
            SettingsGroup(header: String(localized: "Camera"), footer: String(localized: "These settings are stored on the printer.")) {
                if s.canChooseResolution {
                    SettingsSegments(options: s.resolutionSupported.map { (value: $0, title: $0) },
                                     selection: resolutionBinding)
                        .padding(.horizontal, Spacing.l).padding(.vertical, Spacing.m)
                        .disabled(disabled)
                }
                if s.canChooseCamera {
                    SettingsSegments(options: s.cameras.map { (value: $0, title: String(localized: "Camera \($0 + 1)")) },
                                     selection: cameraBinding)
                        .padding(.horizontal, Spacing.l).padding(.vertical, Spacing.m)
                        .disabled(disabled)
                }
            }
        }
        if camera.phase == .loaded, s.timelapse != nil || s.record != nil {
            SettingsGroup {
                if let timelapse = s.timelapse {
                    SettingsToggleRow(title: String(localized: "Timelapse"),
                                      detail: String(localized: "Records a timelapse video of each print."),
                                      isOn: Binding(get: { timelapse }, set: { value in Task { await camera.apply(.timelapse(value)) } }))
                        .disabled(disabled)
                }
                if let record = s.record {
                    SettingsToggleRow(title: String(localized: "Record while printing"),
                                      detail: String(localized: "Saves a video of the print to the printer storage."),
                                      isOn: Binding(get: { record }, set: { value in Task { await camera.apply(.record(value)) } }))
                        .disabled(disabled)
                }
            }
        }
    }
}
