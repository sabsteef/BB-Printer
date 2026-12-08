import CoreGraphics

/// Geometry of the AMS illustration. Pure so it is unit-tested; the view only draws what this says.
nonisolated struct AMSSceneLayout: Equatable {
    enum Side: Equatable { case left, right }

    struct UnitSpec: Equatable {
        let id: Int
        let slotCount: Int
        let isHighTemp: Bool
        let side: Side
    }

    struct UnitFrame: Equatable {
        let id: Int
        let side: Side
        let housing: CGRect
        /// One rect per slot (spool area, inside the housing).
        let spools: [CGRect]
        let pill: CGRect
        /// Top of the front part that carries the slot labels.
        var panelTop: CGFloat
        /// Drawn with the AMSHousing image (a four-slot unit), else with the drawn housing.
        var usesImage = false
        var baseCenter: CGPoint { CGPoint(x: housing.midX, y: housing.maxY) }
    }

    // The AMSHousing image (1016 x 576): width / height, the slot centres as fractions of the width, and where the
    // lid ends and the front of the tray starts as fractions of the height.
    static let housingImageAspect: CGFloat = 1016.0 / 576
    static let housingSlotCentres: [CGFloat] = [0.198, 0.399, 0.596, 0.802]
    static let housingSlotWidth: CGFloat = 0.22
    static let housingLidBottom: CGFloat = 0.325
    static let housingFrontTop: CGFloat = 0.733
    /// Where the spools stand in the image: from the top of the lid area to behind the front of the tray.
    static let housingSpoolTop: CGFloat = 0.05, housingSpoolBottom: CGFloat = 0.85

    let width: CGFloat
    let units: [UnitFrame]
    /// Present only when units sit on both sides.
    let dashedX: CGFloat?
    let midX: CGFloat
    let isLarge: Bool
    let spoolHeight: CGFloat
    let pillWidth: CGFloat
    /// Horizontal span of each half (the full width on single-nozzle printers).
    let leftRegion: ClosedRange<CGFloat>
    let rightRegion: ClosedRange<CGFloat>

    func region(_ side: Side) -> ClosedRange<CGFloat> { side == .left ? leftRegion : rightRegion }

    /// Chip rects of a side, left-aligned in its half; at least a touch target wide, so a crowded row overflows (scrolls).
    func chipFrames(side: Side, count: Int) -> [CGRect] {
        guard count > 0 else { return [] }
        let r = region(side)
        let w = max(Self.minChipWidth, min(Self.maxChipWidth, (r.upperBound - r.lowerBound - CGFloat(count - 1) * Self.chipGap) / CGFloat(count)))
        return (0..<count).map {
            CGRect(x: r.lowerBound + CGFloat($0) * (w + Self.chipGap), y: (Self.tabsHeight - Self.chipHeight) / 2, width: w, height: Self.chipHeight)
        }
    }

    // Vertical stops
    static let pad: CGFloat = 6
    /// Tab chip row at the top of each half.
    static let tabsHeight: CGFloat = 52
    static let chipHeight: CGFloat = 40
    static let chipGap: CGFloat = 4
    static let maxChipWidth: CGFloat = 60
    /// Chips never get narrower than a touch target; a crowded row scrolls.
    static let minChipWidth: CGFloat = 46
    static let captionY: CGFloat = tabsHeight + 8
    static let labelTop: CGFloat = tabsHeight + 14
    static let labelBlock: CGFloat = 22
    static let leader: CGFloat = 8
    static let archPad: CGFloat = 10
    static let baseHeight: CGFloat = 6
    static let housingPad: CGFloat = 2
    static func pillWidth(large: Bool) -> CGFloat { large ? 34 : 26 }
    static let unitGap: CGFloat = 8
    /// The Toolhead image (390 x 479): filament inlets at 24.5% and 75.3% of its width, nozzle tips at the bottom.
    static let headImage = CGSize(width: 390, height: 479)
    static let inletLeft: CGFloat = 95.5 / 390, inletRight: CGFloat = 293.5 / 390
    static let nozzleLeft: CGFloat = 135.5 / 390, nozzleRight: CGFloat = 253.5 / 390
    static let headWidth: CGFloat = 72
    static let headHeight: CGFloat = 72 * 479 / 390
    static let nozzleHeight: CGFloat = 6
    static let feedGap: CGFloat = 30
    // The full-screen view of one unit (solo)
    static let soloMaxSlotWidth: CGFloat = 150
    static let soloSpoolHeight: CGFloat = 320
    static let soloPillWidth: CGFloat = 44

    static func spoolHeight(large: Bool) -> CGFloat { large ? 124 : 78 }
    /// Spool width / height (the SpoolFrame image is 370 x 851) and the slot share it fills: the housing is only as tall
    /// as the widest slot needs, so narrow slots do not leave empty space above and below the spools.
    static let spoolAspect: CGFloat = 370.0 / 851.0
    static let spoolFill: CGFloat = 1.12
    /// Share of the spool height covered by the front panel that carries the slot labels.
    static let panelShare: CGFloat = 0.44
    static func maxSlotWidth(large: Bool) -> CGFloat { large ? 76 : 52 }

    var housingTop: CGFloat { Self.labelTop + Self.labelBlock + Self.leader }
    /// Bottom of the lowest housing: image housings and drawn ones can differ in height.
    let housingBottom: CGFloat
    var toolTop: CGFloat { housingBottom + Self.feedGap }
    var tipY: CGFloat { toolTop + Self.headHeight + Self.nozzleHeight }
    var height: CGFloat { tipY + 14 }

    func nozzleX(_ side: Side, dual: Bool) -> CGFloat {
        guard dual else { return midX }
        let x0 = midX - Self.headWidth / 2
        return x0 + Self.headWidth * (side == .left ? Self.inletLeft : Self.inletRight)
    }

    /// `dual` keeps both halves (and the separator) even when a half shows no unit.
    /// `solo` draws one unit as large as the width allows (the full-screen AMS view).
    init(width: CGFloat, units specs: [UnitSpec], large: Bool, dual: Bool = false, solo: Bool = false) {
        self.width = width
        isLarge = large
        midX = width / 2
        let pw = solo ? Self.soloPillWidth : Self.pillWidth(large: large)
        pillWidth = pw
        let hasLeft = dual || specs.contains { $0.side == .left }, hasRight = dual || specs.contains { $0.side == .right }
        dashedX = hasLeft && hasRight ? width / 2 : nil
        let regions: [Side: ClosedRange<CGFloat>] = {
            if hasLeft && hasRight {
                return [.left: Self.pad...(width / 2 - 6), .right: (width / 2 + 6)...(width - Self.pad)]
            }
            let all = Self.pad...(width - Self.pad)
            return [.left: all, .right: all]
        }()
        leftRegion = regions[.left] ?? Self.pad...(width - Self.pad)
        rightRegion = regions[.right] ?? Self.pad...(width - Self.pad)
        let top = Self.labelTop + Self.labelBlock + Self.leader
        let slotWidths: [Side: CGFloat] = Dictionary(uniqueKeysWithValues: [Side.left, .right].compactMap { side in
            let group = specs.filter { $0.side == side }
            guard !group.isEmpty, let region = regions[side] else { return nil }
            let fixed = group.reduce(CGFloat(0)) { acc, _ in acc + 2 * Self.housingPad + pw + 3 } + CGFloat(group.count - 1) * Self.unitGap
            let slots = group.reduce(0) { $0 + $1.slotCount }
            return (side, min(solo ? Self.soloMaxSlotWidth : Self.maxSlotWidth(large: large), (region.upperBound - region.lowerBound - fixed) / CGFloat(slots)))
        })
        let needed = (slotWidths.values.max() ?? 0) / (Self.spoolAspect * Self.spoolFill)
        let sh = min(solo ? Self.soloSpoolHeight : Self.spoolHeight(large: large), max(needed.rounded(.up), 24))
        spoolHeight = sh
        var frames: [UnitFrame] = []
        for side in [Side.left, .right] {
            let group = specs.filter { $0.side == side }
            guard !group.isEmpty, let slotW = slotWidths[side] else { continue }
            let region = side == .left ? leftRegion : rightRegion
            let fixed = group.reduce(CGFloat(0)) { acc, _ in acc + 2 * Self.housingPad + pw + 3 } + CGFloat(group.count - 1) * Self.unitGap
            let slots = group.reduce(0) { $0 + $1.slotCount }
            let total = fixed + slotW * CGFloat(slots)
            var x = region.lowerBound + (region.upperBound - region.lowerBound - total) / 2
            for spec in group {
                let housingW = CGFloat(spec.slotCount) * slotW + 2 * Self.housingPad
                if spec.slotCount == Self.housingSlotCentres.count && !spec.isHighTemp {
                    let h = housingW / Self.housingImageAspect
                    let housing = CGRect(x: x, y: top, width: housingW, height: h)
                    let spools = Self.housingSlotCentres.map {
                        CGRect(x: housing.minX + housingW * ($0 - Self.housingSlotWidth / 2), y: top + h * Self.housingSpoolTop,
                               width: housingW * Self.housingSlotWidth, height: h * (Self.housingSpoolBottom - Self.housingSpoolTop))
                    }
                    frames.append(UnitFrame(id: spec.id, side: side, housing: housing, spools: spools,
                                            pill: CGRect(x: housing.maxX + 3, y: housing.minY + h * 0.15, width: pw, height: h * 0.8),
                                            panelTop: top + h * Self.housingFrontTop, usesImage: true))
                } else {
                    let housing = CGRect(x: x, y: top, width: housingW, height: Self.archPad + sh + 4 + Self.baseHeight)
                    let spools = (0..<spec.slotCount).map {
                        CGRect(x: housing.minX + Self.housingPad + CGFloat($0) * slotW, y: top + Self.archPad, width: slotW, height: sh)
                    }
                    frames.append(UnitFrame(id: spec.id, side: side, housing: housing, spools: spools,
                                            pill: CGRect(x: housing.maxX + 3, y: housing.minY, width: pw, height: housing.height),
                                            panelTop: top + Self.archPad + sh * (1 - Self.panelShare)))
                }
                x += housingW + pw + 3 + Self.unitGap
            }
        }
        units = frames
        housingBottom = frames.map(\.housing.maxY).max() ?? (top + Self.archPad + sh + 4 + Self.baseHeight)
    }
}
