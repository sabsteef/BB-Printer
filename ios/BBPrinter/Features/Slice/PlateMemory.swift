import Foundation

/// Remembers which build plate the user sliced for, per plate marker the printer's camera reports
/// (`print.device.plate.cur_id`, e.g. "P0301"). The printer does not say which plate type a marker is,
/// so the app learns it from the user's own choices.
nonisolated struct PlateMemory {
    private static let byMarkerKey = "slicePlateByMarker"
    private static let lastKey = "sliceLastPlate"
    /// Marker ids are short codes; anything else is ignored rather than stored.
    private static let maxMarkerLength = 32

    let defaults: UserDefaults

    static var standard: PlateMemory { PlateMemory(defaults: .standard) }

    /// The plate to preselect: the one learned for this marker, else the last one sliced for.
    func preferred(marker: String?) -> PrintBedType? {
        if let marker = Self.valid(marker),
           let raw = (defaults.dictionary(forKey: Self.byMarkerKey) as? [String: String])?[marker],
           let bed = PrintBedType(rawValue: raw) {
            return bed
        }
        return defaults.string(forKey: Self.lastKey).flatMap(PrintBedType.init(rawValue:))
    }

    func remember(_ bed: PrintBedType, marker: String?) {
        defaults.set(bed.rawValue, forKey: Self.lastKey)
        guard let marker = Self.valid(marker) else { return }
        let known = (defaults.dictionary(forKey: Self.byMarkerKey) as? [String: String]) ?? [:]
        defaults.set(known.merging([marker: bed.rawValue]) { _, new in new }, forKey: Self.byMarkerKey)
    }

    private static func valid(_ marker: String?) -> String? {
        guard let marker, !marker.isEmpty, marker.count <= maxMarkerLength,
              marker.allSatisfy({ $0.isASCII && ($0.isLetter || $0.isNumber) }) else { return nil }
        return marker
    }
}
