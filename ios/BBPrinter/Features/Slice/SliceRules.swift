import Foundation

/// Pure choices of the setup screen: families, defaults from the loaded trays, and why Slice is off.
nonisolated enum SliceRules {
    /// The engines in v1 handle one or two colours (BS for one, Orca for two).
    static let maxColours = 2

    /// "PLA-CF" and "PLA Basic" are the PLA family; "TPU 95A" is TPU. Empty for an unknown type.
    static func family(_ type: String?) -> String {
        guard let type else { return "" }
        let head = type.uppercased().prefix { $0.isLetter || $0.isNumber }
        return String(head)
    }

    static func sameFamily(_ a: String?, _ b: String?) -> Bool {
        let fa = family(a)
        return !fa.isEmpty && fa == family(b)
    }

    /// Process presets for the mounted nozzle, quality ordered by layer height; presets without a nozzle fit any.
    static func processes(_ presets: SlicerPresets, nozzle: Double?) -> [SlicerPreset] {
        presets.processes
            .filter { preset in
                guard let nozzle, let size = preset.nozzle else { return true }
                return abs(size - nozzle) < 0.001
            }
            .sorted { ($0.layerHeight ?? 0) < ($1.layerHeight ?? 0) }
    }

    static func defaultProcess(in list: [SlicerPreset]) -> SlicerPreset? {
        list.first(where: \.isDefault) ?? list.first
    }

    static func defaultBedType(from allowed: [PrintBedType]) -> PrintBedType? {
        allowed.contains(.textured) ? .textured : allowed.first
    }

    /// Filament presets a spool may be overridden with: the same family as the material in the spool
    /// (or the model's, when no spool is chosen). TPU presets are not offered for a spool that is not external.
    /// `nozzle` keeps only presets made for that nozzle (the bridge refuses a filament preset for another one).
    static func overrides(_ presets: SlicerPresets, tray: PrintTray?, colourType: String, nozzle: Double? = nil) -> [SlicerPreset] {
        let material = tray?.material ?? colourType
        return presets.filaments.filter { preset in
            guard sameFamily(preset.filamentType, material) else { return false }
            if let nozzle, let size = preset.nozzle, abs(size - nozzle) >= 0.001 { return false }
            if preset.externalOnly || PrintRules.isTPUFamily(preset.filamentType ?? "") { return tray?.isExternal ?? true }
            return true
        }
    }

    /// The preset that goes with a spool: exact filament id from the spool, then a name that contains the spool's
    /// brand line, then the first of the family. nil when the family has no preset.
    static func autoPreset(tray: PrintTray?, colourType: String, presets: SlicerPresets, nozzle: Double? = nil) -> SlicerPreset? {
        let candidates = overrides(presets, tray: tray, colourType: colourType, nozzle: nozzle)
        if let id = tray?.trayInfoIdx, let exact = candidates.first(where: { $0.filamentID == id }) { return exact }
        if let brand = tray?.subBrand?.lowercased(), !brand.isEmpty,
           let byName = candidates.first(where: { brand.contains($0.name.lowercased()) || $0.name.lowercased().contains(brand) }) {
            return byName
        }
        return candidates.first(where: \.isDefault) ?? candidates.first
    }

    /// Whether a spool can take this colour at all (empty, HT, TPU and already-used spools cannot).
    static func block(_ tray: PrintTray, colourType: String, taken: Set<TrayKey>) -> TrayBlock? {
        let filament = FilamentMeta(id: 0, type: colourType, color: "", usedGrams: 0, usedMeters: 0, extruder: -1)
        return PrintRules.block(tray, for: filament, taken: taken)
    }

    /// Fills each colour with the best free spool: same material first, then the nearest colour.
    /// Colours without a fitting spool stay nil so the user must choose.
    ///
    /// With two colours and loaded spools on both sides of a dual-nozzle printer, the second colour prefers the side
    /// the first one is not on (the slicer then has one filament per nozzle). Material and colour matching still decide
    /// within the candidates; the side only breaks a choice the material allows.
    static func defaultTrays(colours: [SliceColour], trays: [PrintTray]) -> [TrayKey?] {
        var taken: Set<TrayKey> = []
        var sidesUsed: Set<Int> = []
        let spread = colours.count == 2 && loadedSides(trays).count == 2
        return colours.map { colour in
            let free = trays.filter { block($0, colourType: colour.type, taken: taken) == nil }
            let sameMaterial = free.filter { !PrintRules.materialMismatch(filament: colour.type, tray: $0.material) }
            var pool = colour.type.isEmpty ? free : sameMaterial
            if spread, !sidesUsed.isEmpty {
                let otherSide = pool.filter { $0.extruder.map { !sidesUsed.contains($0) } ?? false }
                if !otherSide.isEmpty { pool = otherSide }
            }
            let best = pool.min { distance(colour.color, $0.colorHex) < distance(colour.color, $1.colorHex) }
            if let best {
                taken.insert(best.key)
                if let side = best.extruder { sidesUsed.insert(side) }
            }
            return best?.key
        }
    }

    /// Nozzles (0 right, 1 left) that have at least one loaded, usable spool.
    static func loadedSides(_ trays: [PrintTray]) -> Set<Int> {
        Set(trays.filter { !$0.isEmpty && !$0.isHT && $0.extruderReported }.compactMap(\.extruder))
    }

    /// Where one filament of the sliced file must be fed from, and what is wrong with the spool chosen for it.
    struct SideNeed: Equatable, Sendable {
        enum Problem: Equatable, Sendable {
            /// The spool picked in the setup (label) feeds the other nozzle.
            case chosenOnOtherSide(label: String)
            /// No loaded spool feeds this nozzle at all.
            case noLoadedSpool
        }

        /// 1-based filament number.
        let index: Int
        /// 0 right, 1 left, -1 unknown.
        let extruder: Int
        /// AMS units and external spool that feed the nozzle.
        let sources: [String]
        let problem: Problem?
    }

    /// One entry per chosen filament. `extruders` is the bridge's per-filament result (printjob numbering).
    static func sideNeeds(extruders: [Int], choices: [(index: Int, tray: TrayKey?)], trays: [PrintTray]) -> [SideNeed] {
        choices.map { choice in
            let extruder = choice.index >= 1 && choice.index <= extruders.count ? extruders[choice.index - 1] : -1
            guard extruder == 0 || extruder == 1 else {
                return SideNeed(index: choice.index, extruder: -1, sources: [], problem: nil)
            }
            let chosen = choice.tray.flatMap { key in trays.first { $0.key == key } }
            var problem: SideNeed.Problem?
            if let chosen, let side = chosen.extruder, side != extruder {
                problem = .chosenOnOtherSide(label: chosen.label)
            } else if !loadedSides(trays).contains(extruder) {
                problem = .noLoadedSpool
            }
            return SideNeed(index: choice.index, extruder: extruder,
                            sources: PrintRules.sideSources(extruder: extruder, trays: trays), problem: problem)
        }
    }

    private static func distance(_ a: String?, _ b: String?) -> Double {
        guard let x = rgb(a), let y = rgb(b) else { return .greatestFiniteMagnitude }
        return ((x.0 - y.0) * (x.0 - y.0) + (x.1 - y.1) * (x.1 - y.1) + (x.2 - y.2) * (x.2 - y.2)).squareRoot()
    }

    private static func rgb(_ hex: String?) -> (Double, Double, Double)? {
        guard var digits = hex else { return nil }
        if digits.hasPrefix("#") { digits.removeFirst() }
        guard digits.count == 6 || digits.count == 8, let value = UInt32(digits.prefix(6), radix: 16) else { return nil }
        return (Double(value >> 16 & 0xFF), Double(value >> 8 & 0xFF), Double(value & 0xFF))
    }

    /// Plain-language side of the printer a spool feeds, nil when unknown.
    static func sideName(_ tray: PrintTray) -> String? { tray.extruder.flatMap(PrintRules.extruderName) }

    /// Plates of a MakerWorld profile for the setup screen. The listing gives one colour list for the whole
    /// profile, so every plate shows it; the slicer decides what a plate really needs.
    static func plates(for profile: ModelProfile) -> [SlicePlate] {
        let colours = profile.filaments.map { SliceColour(type: $0.type, color: $0.color) }
        return (1...max(1, profile.plates)).map { SlicePlate(index: $0, colours: colours) }
    }
}
