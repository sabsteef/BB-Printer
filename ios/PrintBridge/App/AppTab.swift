import Foundation

enum AppTab: String, Hashable, CaseIterable {
    case models, devices, me

    /// `printbridge://<host>` links, e.g. from a notification. `files` and `alerts` open the Devices tab and push the
    /// matching screen (see `DeviceRoute`); the old `printer` host still opens Devices.
    init?(deepLink url: URL) {
        guard let host = Self.host(of: url) else { return nil }
        if let tab = AppTab(rawValue: host) {
            self = tab
        } else if host == "printer" || DeviceRoute(rawValue: host) != nil {
            self = .devices
        } else {
            return nil
        }
    }

    fileprivate static func host(of url: URL) -> String? {
        guard url.scheme?.lowercased() == "printbridge" else { return nil }
        return url.host()?.lowercased()
    }
}

/// Screens pushed on the Devices tab. Deep links to `files` and `alerts` land here.
enum DeviceRoute: String, Hashable {
    case files, alerts, settings, control, motion, ams

    init?(deepLink url: URL) {
        guard let host = AppTab.host(of: url), let route = DeviceRoute(rawValue: host),
              [.files, .alerts].contains(route) else { return nil }
        self = route
    }
}
