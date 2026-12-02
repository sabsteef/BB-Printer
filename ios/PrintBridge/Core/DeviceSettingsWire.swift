import Foundation

/// The three AMS read/calibration switches from `print.ams`. A nil flag is not shown by the report (LIVE).
nonisolated struct AMSSettings: Decodable, Sendable, Equatable {
    var startupRead: Bool?
    var trayRead: Bool?
    var remainCalibrate: Bool?

    init(startupRead: Bool? = nil, trayRead: Bool? = nil, remainCalibrate: Bool? = nil) {
        self.startupRead = startupRead
        self.trayRead = trayRead
        self.remainCalibrate = remainCalibrate
    }

    enum CodingKeys: String, CodingKey {
        case startupRead = "startup_read", trayRead = "tray_read", remainCalibrate = "remain_calibrate"
    }
}

/// The printer takes the three flags as one set, so a request always carries all of them.
nonisolated struct AMSSettingsRequest: Encodable, Sendable, Equatable {
    let startupRead: Bool
    let trayRead: Bool
    let remainCalibrate: Bool

    enum CodingKeys: String, CodingKey {
        case startupRead = "startup_read", trayRead = "tray_read", remainCalibrate = "remain_calibrate"
    }
}

/// Camera values from `print.ipcam`. Empty or nil while the report does not show them (LIVE).
nonisolated struct CameraSettings: Decodable, Sendable, Equatable {
    var resolution: String?
    var resolutionSupported: [String]
    var currentCamera: Int?
    var cameras: [Int]
    var timelapse: Bool?
    var record: Bool?

    init(resolution: String? = nil, resolutionSupported: [String] = [], currentCamera: Int? = nil, cameras: [Int] = [],
         timelapse: Bool? = nil, record: Bool? = nil) {
        self.resolution = resolution
        self.resolutionSupported = resolutionSupported
        self.currentCamera = currentCamera
        self.cameras = cameras
        self.timelapse = timelapse
        self.record = record
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        resolution = try c.decodeIfPresent(String.self, forKey: .resolution).flatMap { $0.isEmpty ? nil : $0 }
        resolutionSupported = try c.decodeIfPresent([String].self, forKey: .resolutionSupported) ?? []
        currentCamera = try c.decodeIfPresent(Int.self, forKey: .currentCamera)
        cameras = try c.decodeIfPresent([Int].self, forKey: .cameras) ?? []
        timelapse = try c.decodeIfPresent(Bool.self, forKey: .timelapse)
        record = try c.decodeIfPresent(Bool.self, forKey: .record)
    }

    enum CodingKeys: String, CodingKey {
        case resolution, cameras, timelapse, record
        case resolutionSupported = "resolution_supported"
        case currentCamera = "current_camera"
    }

    /// Resolution is only a choice when the printer offers two or more.
    var canChooseResolution: Bool { resolutionSupported.count >= 2 }
    var canChooseCamera: Bool { cameras.count >= 2 }
}

/// One camera change; the bridge accepts exactly one field per request.
nonisolated enum CameraChange: Sendable, Equatable {
    case resolution(String)
    case camera(Int)
    case timelapse(Bool)
    case record(Bool)
}

nonisolated struct CameraChangeRequest: Encodable, Sendable, Equatable {
    var resolution: String?
    var cameraID: Int?
    var timelapse: Bool?
    var record: Bool?

    init(_ change: CameraChange) {
        switch change {
        case .resolution(let value): resolution = value
        case .camera(let value): cameraID = value
        case .timelapse(let value): timelapse = value
        case .record(let value): record = value
        }
    }

    enum CodingKeys: String, CodingKey {
        case resolution, timelapse, record
        case cameraID = "camera_id"
    }
}

/// What the door check does when the door opens during a print. Bridge wire values.
nonisolated enum DoorMode: String, Sendable, Equatable {
    case off, warning, pause
}

/// `GET /api/v1/safety`: door check and idle heating protection, each only when the printer offers it.
nonisolated struct SafetySettings: Decodable, Sendable, Equatable {
    struct Door: Decodable, Sendable, Equatable {
        var supported: Bool
        /// nil while the report does not show it, or for a mode the app does not know.
        var mode: DoorMode?

        init(supported: Bool = false, mode: DoorMode? = nil) {
            self.supported = supported
            self.mode = mode
        }

        init(from decoder: any Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            supported = try c.decodeIfPresent(Bool.self, forKey: .supported) ?? false
            mode = try c.decodeIfPresent(String.self, forKey: .mode).flatMap(DoorMode.init(rawValue:))
        }

        enum CodingKeys: String, CodingKey { case supported, mode }
    }

    struct Toggle: Decodable, Sendable, Equatable {
        var supported = false
        var enabled: Bool?
    }

    var door: Door
    var idleHeating: Toggle

    init(door: Door = Door(), idleHeating: Toggle = Toggle()) {
        self.door = door
        self.idleHeating = idleHeating
    }

    enum CodingKeys: String, CodingKey {
        case door, idleHeating = "idle_heating"
    }
}

nonisolated struct DoorModeRequest: Encodable, Sendable {
    let doorMode: String
    enum CodingKeys: String, CodingKey { case doorMode = "door_mode" }
}
