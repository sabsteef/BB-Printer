import Foundation

/// Which spool an extruder is fed from: an AMS unit and slot, or an external spool (254/255).
nonisolated struct TrayRef: Equatable, Sendable {
    let amsID: Int
    let slot: Int

    /// Decodes an H2D extruder's `snow` field: `ams_id << 8 | slot`.
    init?(packed: Int?) {
        guard let packed, packed >= 0 else { return nil }
        amsID = (packed >> 8) & 0xFF
        slot = packed & 0xFF
        // Slot 0xFF means nothing is loaded: idle extruders report 0xFFFF and 0xFEFF (live 2026-12-08), while a
        // loaded external spool is 0xFF00 / 0xFE00.
        if slot == 0xFF { return nil }
    }

    init(amsID: Int, slot: Int) {
        self.amsID = amsID
        self.slot = slot
    }
}

nonisolated struct AMSStatus: Equatable, Sendable {
    struct Spool: Equatable, Sendable, Identifiable {
        let id: Int
        let material: String?
        let subBrand: String?
        /// RRGGBBAA, as sent by the printer.
        let colorHex: String?
        /// Remaining filament in percent; nil when unknown (spools without RFID report -1).
        let remainPercent: Int?
        /// Raw tray `state`; 10 means no spool. nil when the report has none.
        var state: Int? = nil
        /// Bambu filament id of the loaded spool (`tray_info_idx`, e.g. "GFA00"); nil when empty or unknown.
        var trayInfoIdx: String? = nil
        /// The spool carries an RFID chip (`tag_uid`/`tray_uuid` not all zeros): the printer reads its settings itself.
        var hasTag = false
        /// Nozzle range stored for the tray; nil when the report has none.
        var nozzleRange: ClosedRange<Int>? = nil
        /// Flow calibration index the printer uses for the tray (`cali_idx`); -1 none chosen, nil not reported.
        var caliIdx: Int? = nil

        var isEmpty: Bool { material == nil }
    }

    struct Unit: Equatable, Sendable, Identifiable {
        let id: Int
        let humidityPercent: Int?
        let temperature: Double?
        let dryingMinutesLeft: Int?
        let slots: [Spool]
        /// Low nibble of the unit's `info` (hex): 1 AMS, 2 AMS lite, 3 AMS 2 Pro, 4 AMS HT; nil when not reported.
        var typeCode: Int? = nil
        /// Bits 8-11 of `info`: extruder the unit feeds (0 right/main, 1 left, 0xE shared); nil when not reported.
        var extruderAttach: Int? = nil
        /// Coarse humidity level 1-5 (`humidity`), used when no percentage is reported.
        var humidityLevel: Int? = nil
    }

    let units: [Unit]
    /// External spools; 255 feeds the main (right) extruder and 254 the left one on dual-nozzle printers.
    let externalSpools: [Spool]

    init(units: [Unit], externalSpools: [Spool]) {
        self.units = units
        self.externalSpools = externalSpools
    }

    /// Only the given unit, no external spools: what the full-screen AMS view draws.
    func only(unitID: Int) -> AMSStatus {
        AMSStatus(units: units.filter { $0.id == unitID }, externalSpools: [])
    }

    init(print: JSONValue?) {
        let units: [JSONValue] = print?["ams"]?["ams"]?.array ?? []
        self.units = units.compactMap(Self.unit)
        let external: [JSONValue] = print?["vir_slot"]?.array ?? print?["vt_tray"].map { [$0] } ?? []
        externalSpools = external.compactMap(Self.spool).sorted { $0.id < $1.id }
    }

    private static func unit(_ json: JSONValue) -> Unit? {
        guard let id = json["id"]?.int else { return nil }
        let trays: [JSONValue] = json["tray"]?.array ?? []
        let dry = json["dry_time"]?.int ?? 0
        let info = json["info"]?.string.flatMap { Int($0, radix: 16) }
        return Unit(id: id,
                    humidityPercent: json["humidity_raw"]?.int,
                    temperature: json["temp"]?.number,
                    dryingMinutesLeft: dry > 0 ? dry : nil,
                    slots: trays.compactMap(spool),
                    typeCode: info.map { $0 & 0xF },
                    extruderAttach: info.map { ($0 >> 8) & 0xF },
                    humidityLevel: json["humidity"]?.int)
    }

    private static func spool(_ json: JSONValue) -> Spool? {
        guard let id = json["id"]?.int else { return nil }
        let material = json["tray_type"]?.string.flatMap { $0.isEmpty ? nil : $0 }
        let remain = json["remain"]?.int
        return Spool(id: id,
                     material: material,
                     subBrand: json["tray_sub_brands"]?.string.flatMap { $0.isEmpty ? nil : $0 },
                     colorHex: material == nil ? nil : json["tray_color"]?.string,
                     remainPercent: remain.flatMap { (0...100).contains($0) ? $0 : nil },
                     state: json["state"]?.int,
                     trayInfoIdx: json["tray_info_idx"]?.string.flatMap { $0.isEmpty ? nil : $0 },
                     hasTag: isTag(json["tag_uid"]?.string) || isTag(json["tray_uuid"]?.string),
                     nozzleRange: range(json["nozzle_temp_min"]?.int, json["nozzle_temp_max"]?.int),
                     caliIdx: json["cali_idx"]?.int)
    }

    private static func isTag(_ value: String?) -> Bool {
        guard let value, !value.isEmpty else { return false }
        return value.contains { $0 != "0" }
    }

    private static func range(_ lo: Int?, _ hi: Int?) -> ClosedRange<Int>? {
        guard let lo, let hi, lo > 0, lo <= hi else { return nil }
        return lo...hi
    }
}
