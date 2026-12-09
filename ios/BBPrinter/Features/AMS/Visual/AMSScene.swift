import SwiftUI

/// Identifies a slot: AMS unit id (or 254/255 for external) and slot id.
struct AMSSlotRef: Hashable, Identifiable {
    let amsID: Int
    let slot: Int
    var id: Self { self }
}

/// What a tap on the illustration hits.
enum AMSSceneTarget: Hashable {
    case slot(AMSSlotRef)
    case humidity(unitID: Int)
    /// The housing / caption area (behind the spools).
    case unit(unitID: Int)
}

/// Housing with a tall rounded lid, like the unit seen from the front.
private nonisolated struct HousingShape: Shape {
    func path(in rect: CGRect) -> Path {
        let lid = min(rect.height * 0.32, 44, rect.width / 2)
        return Path(roundedRect: rect, cornerRadii: RectangleCornerRadii(topLeading: lid, bottomLeading: 6, bottomTrailing: 6, topTrailing: lid))
    }
}

/// The AMS illustration. Per nozzle side (left/right halves) a row of tab chips picks ONE thing drawn
/// large: an AMS unit (housing, spools, humidity pill) or the external spool ("Ext"). The shown item is
/// fed by a line to its nozzle. Transparent targets on top carry the taps (`wrap`) and VoiceOver.
struct AMSScene<Wrap: View>: View {
    let ams: AMSStatus
    let activeTray: TrayRef?
    let extruders: [PrinterStatus.Extruder]
    var nozzleDiameter: String?
    var isLarge = false
    /// One unit drawn as large as the width allows, without tabs, feed lines and printhead (full-screen view).
    var isSolo = false
    /// A unit requested from outside (dashboard link, tab tap): its side switches to it.
    var selectedUnitID: Int?
    /// An external spool requested from outside (dashboard tap): its side switches to Ext.
    var selectedExternalID: Int?
    /// Spool drawn with a teal selection ring (detail screen).
    var selectedSlot: AMSSlotRef?
    /// Reports what each half draws, on appear and whenever it changes (detail screen).
    var onShownChange: ((AMSSceneTabs.Shown) -> Void)?
    /// Called after a chip tap (detail screen).
    var onSelectTab: ((AMSSceneLayout.Side, AMSSceneTabs.Item) -> Void)?
    @ViewBuilder let wrap: (AMSSceneTarget, AnyView) -> Wrap
    @State private var picked: [AMSSceneLayout.Side: AMSSceneTabs.Item] = [:]

    init(ams: AMSStatus, activeTray: TrayRef?, extruders: [PrinterStatus.Extruder], nozzleDiameter: String? = nil, isLarge: Bool = false,
         isSolo: Bool = false, selectedUnitID: Int? = nil, selectedExternalID: Int? = nil, selectedSlot: AMSSlotRef? = nil,
         onShownChange: ((AMSSceneTabs.Shown) -> Void)? = nil,
         onSelectTab: ((AMSSceneLayout.Side, AMSSceneTabs.Item) -> Void)? = nil,
         @ViewBuilder wrap: @escaping (AMSSceneTarget, AnyView) -> Wrap) {
        self.ams = ams; self.activeTray = activeTray; self.extruders = extruders; self.nozzleDiameter = nozzleDiameter
        self.isLarge = isLarge || isSolo; self.isSolo = isSolo; self.selectedUnitID = selectedUnitID; self.selectedExternalID = selectedExternalID; self.selectedSlot = selectedSlot
        self.onShownChange = onShownChange
        self.onSelectTab = onSelectTab; self.wrap = wrap
    }

    private typealias Side = AMSSceneLayout.Side
    private typealias Item = AMSSceneTabs.Item

    private var dual: Bool { !isSolo && extruders.count >= 2 }
    private var sides: [Side] { AMSSceneTabs.sides(dual: dual) }

    /// What a half currently shows: a unit, or the external spool (a missing report entry draws as empty).
    private struct Shown {
        let side: Side
        let id: Int
        let unit: AMSStatus.Unit?
        let external: AMSStatus.Spool?
    }

    private func selection(_ side: Side) -> Item {
        AMSSceneTabs.resolve(picked[side], side: side, in: ams, extruders: extruders, dual: dual)
    }

    private var shown: [Shown] {
        sides.compactMap { side in
            switch selection(side) {
            case .unit(let id):
                return ams.units.first { $0.id == id }.map { Shown(side: side, id: id, unit: $0, external: nil) }
            case .external:
                let id = AMSSceneTabs.externalID(side: side, in: ams, dual: dual)
                let spool = ams.externalSpools.first { $0.id == id }
                    ?? AMSStatus.Spool(id: id, material: nil, subBrand: nil, colorHex: nil, remainPercent: nil)
                return Shown(side: side, id: id, unit: nil, external: spool)
            }
        }
    }

    private var shownItems: AMSSceneTabs.Shown {
        Dictionary(uniqueKeysWithValues: sides.map { ($0, selection($0)) })
    }

    /// Last measured width; a typical phone card width until the first layout pass.
    @State private var sceneWidth: CGFloat = 360

    private func layout(width: CGFloat) -> AMSSceneLayout {
        AMSSceneLayout(width: width, units: shown.map {
            .init(id: $0.id, slotCount: max($0.unit?.slots.count ?? 1, 1), isHighTemp: $0.unit.map(AMSVisual.isHighTemp) ?? false, side: $0.side)
        }, large: isLarge, dual: dual, solo: isSolo)
    }

    /// Solo leaves out the tab row on top and everything below the housing.
    private var soloTop: CGFloat { isSolo ? AMSSceneLayout.tabsHeight : 0 }

    private func visibleHeight(_ l: AMSSceneLayout) -> CGFloat {
        isSolo ? l.housingBottom + 12 - soloTop : l.height
    }

    var body: some View {
        // The housing height follows the slot width, so the scene height depends on the real width.
        let height = visibleHeight(layout(width: sceneWidth))
        GeometryReader { geo in
            let l = layout(width: geo.size.width)
            ZStack(alignment: .topLeading) {
                if !isSolo { lines(l) }
                ForEach(shown, id: \.id) { item in
                    if let frame = l.units.first(where: { $0.id == item.id }) {
                        if let unit = item.unit { unitView(unit, frame, l) } else if let spool = item.external { externalView(spool, frame) }
                    }
                }
                if !isSolo {
                    toolhead(l)
                    chips(l)
                }
                targets(l)
            }
            .offset(y: -soloTop)
        }
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { sceneWidth = $0 }
        .frame(height: height)
        .clipShape(Rectangle().inset(by: isSolo ? 0 : -40))
        .background {
            RoundedRectangle(cornerRadius: Radius.card).fill(AMSScenePalette.surface)
                .overlay { RoundedRectangle(cornerRadius: Radius.card).strokeBorder(Color.white.opacity(0.08), lineWidth: 1) }
        }
        .dynamicTypeSize(...DynamicTypeSize.xLarge)
        .onAppear {
            adopt(selectedUnitID)
            if let id = selectedExternalID { picked[AMSSceneTabs.side(ofExternal: id, dual: dual)] = .external }
            onShownChange?(shownItems)
        }
        .onChange(of: selectedUnitID) { _, id in adopt(id) }
        .onChange(of: shownItems) { _, items in onShownChange?(items) }
    }

    /// A unit requested from outside (dashboard link, spool tap) becomes the tab of its side.
    private func adopt(_ id: Int?) {
        guard let id, let unit = ams.units.first(where: { $0.id == id }) else { return }
        picked[AMSSceneTabs.side(of: unit, dual: dual)] = .unit(id)
    }

    // MARK: Drawing helpers

    private func at<V: View>(_ rect: CGRect, @ViewBuilder _ content: () -> V) -> some View {
        content().frame(width: rect.width, height: rect.height).position(x: rect.midX, y: rect.midY)
    }

    // MARK: Tab chips

    private func chips(_ l: AMSSceneLayout) -> some View {
        ZStack(alignment: .topLeading) {
            ForEach(sides, id: \.self) { side in
                let items = AMSSceneTabs.items(side: side, in: ams, dual: dual)
                let frames = l.chipFrames(side: side, count: items.count)
                let region = l.region(side)
                let row = HStack(spacing: AMSSceneLayout.chipGap) {
                    ForEach(Array(zip(items, frames).enumerated()), id: \.offset) { _, pair in chip(pair.0, width: pair.1.width, side: side) }
                }
                // A plain row while the chips fit; a scrolling one only when a side has more units than room.
                ViewThatFits(in: .horizontal) {
                    row.frame(maxWidth: .infinity, alignment: .leading)
                    ScrollViewReader { proxy in
                        ScrollView(.horizontal, showsIndicators: false) { row }
                            .onAppear { proxy.scrollTo(selection(side)) }
                            .onChange(of: selection(side)) { _, item in withAnimation { proxy.scrollTo(item) } }
                    }
                }
                .frame(width: region.upperBound - region.lowerBound, height: AMSSceneLayout.tabsHeight)
                .offset(x: region.lowerBound, y: 0)
            }
        }
    }

    /// Chip drawn 28pt high inside a full touch-target tall hit area.
    private func chip(_ item: Item, width: CGFloat, side: Side) -> some View {
        let current = selection(side)
        let isSelected = item == current
        let feeding = AMSSceneTabs.feedingItem(side: side, in: ams, extruders: extruders, dual: dual)
        return Button {
            picked[side] = item
            onSelectTab?(side, item)
        } label: {
            ZStack(alignment: .topTrailing) {
                chipFace(item)
                    .frame(width: width, height: AMSSceneLayout.chipHeight)
                    .background(isSelected ? AMSScenePalette.chipSelected : AMSScenePalette.pill, in: .rect(cornerRadius: 10))
                    .overlay {
                        RoundedRectangle(cornerRadius: 10)
                            .strokeBorder(isSelected ? Color.white.opacity(0.75) : Color.white.opacity(0.1), lineWidth: isSelected ? 1.5 : 1)
                    }
                if AMSSceneTabs.showsFeedDot(item, selected: current, side: side, in: ams, extruders: extruders, dual: dual) {
                    Circle().fill(AMSScenePalette.teal).frame(width: 7, height: 7).offset(x: -1, y: 1)
                }
            }
            .frame(width: width, height: AMSSceneLayout.tabsHeight)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .id(item)
        .accessibilityLabel(AMSSceneTabs.accessibilityLabel(item, side: side, isSelected: isSelected, isFeeding: item == feeding, in: ams, dual: dual))
        .accessibilityAddTraits(isSelected ? .isSelected : [])
    }

    /// A unit chip shows the unit with one bar per spool in its colour; the external chip "Ext" and its spool.
    @ViewBuilder private func chipFace(_ item: Item) -> some View {
        switch item {
        case .unit(let id):
            let slots = ams.units.first { $0.id == id }?.slots ?? []
            ZStack(alignment: .bottom) {
                UnevenRoundedRectangle(cornerRadii: .init(topLeading: 8, bottomLeading: 3, bottomTrailing: 3, topTrailing: 8))
                    .fill(AMSScenePalette.housing)
                Rectangle().fill(AMSScenePalette.hub).frame(height: 8)
                HStack(spacing: 2.5) {
                    ForEach(Array(slots.enumerated()), id: \.offset) { _, spool in
                        Capsule().fill(Self.swatch(spool)).frame(width: 5, height: 13)
                    }
                }
                .padding(.bottom, 3)
            }
            .frame(width: 34, height: 24)
        case .external:
            let spool = ams.externalSpools.first
            VStack(spacing: 2) {
                Text("Ext").font(.caption2.weight(.medium)).foregroundStyle(AMSScenePalette.text)
                Capsule().fill(spool.map(Self.swatch) ?? AMSScenePalette.hub).frame(width: 5, height: 12)
            }
        }
    }

    /// Colour of a spool in small marks: the filament colour, dark for an empty slot, grey when unknown.
    static func swatch(_ spool: AMSStatus.Spool) -> Color {
        switch AMSVisual.fill(for: spool) {
        case .solid(let rgb): Color(rgb.uiColor)
        case .transparent: Color(red: 0.62, green: 0.82, blue: 0.9).opacity(0.6)
        case .unknown: AMSScenePalette.muted
        case .empty: AMSScenePalette.hub
        }
    }

    // MARK: Lines (dashed separator, feed lines, leaders)

    private func lines(_ l: AMSSceneLayout) -> some View {
        Canvas { ctx, _ in
            if let x = l.dashedX {
                var p = Path()
                p.move(to: CGPoint(x: x, y: 8)); p.addLine(to: CGPoint(x: x, y: l.height - 12))
                ctx.stroke(p, with: .color(AMSScenePalette.line), style: StrokeStyle(lineWidth: 1, dash: [4, 4]))
            }
            var feeds: [(Path, Bool)] = []
            for item in shown {
                guard let frame = l.units.first(where: { $0.id == item.id }) else { continue }
                let nx = l.nozzleX(frame.side, dual: dual)
                let yMid = l.housingBottom + 8
                var p = Path()
                p.move(to: frame.baseCenter)
                p.addLine(to: CGPoint(x: frame.baseCenter.x, y: yMid))
                p.addLine(to: CGPoint(x: nx, y: yMid))
                p.addLine(to: CGPoint(x: nx, y: l.toolTop + 2))
                feeds.append((p, activeTray?.amsID == item.id))
                for (spool, rect) in zip(item.unit?.slots ?? [item.external].compactMap { $0 }, frame.spools) where !spool.isEmpty {
                    var leader = Path()
                    leader.move(to: CGPoint(x: rect.midX, y: AMSSceneLayout.labelTop + 20))
                    leader.addLine(to: CGPoint(x: rect.midX, y: rect.minY))
                    ctx.stroke(leader, with: .color(AMSScenePalette.dim), style: StrokeStyle(lineWidth: 1, lineCap: .round, dash: [1, 3]))
                }
            }
            for (path, active) in feeds.sorted(by: { !$0.1 && $1.1 }) {
                ctx.stroke(path, with: .color(active ? AMSScenePalette.teal : AMSScenePalette.line),
                           style: StrokeStyle(lineWidth: active ? 2 : 1.5, lineCap: .round, lineJoin: .round))
            }
        }
        .accessibilityHidden(true)
    }

    // MARK: Units

    private func housing(_ frame: AMSSceneLayout.UnitFrame) -> some View {
        at(frame.housing) {
            HousingShape()
                .fill(LinearGradient(colors: [AMSScenePalette.color(0x30363E), AMSScenePalette.housing], startPoint: .top, endPoint: .bottom))
                .overlay {
                    HousingShape().stroke(Color.white.opacity(0.16), lineWidth: 1)
                }
        }
    }

    /// Part of the housing image between two heights (fractions), drawn over the spools: the glass lid, the tray front.
    private func housingImagePart(_ frame: AMSSceneLayout.UnitFrame, from: CGFloat, to: CGFloat) -> some View {
        at(frame.housing) {
            Image("AMSHousing").resizable()
                .mask(alignment: .top) {
                    GeometryReader { g in
                        Rectangle().frame(height: g.size.height * (to - from)).offset(y: g.size.height * from)
                    }
                }
        }
    }

    private func unitView(_ unit: AMSStatus.Unit, _ frame: AMSSceneLayout.UnitFrame, _ l: AMSSceneLayout) -> some View {
        ZStack {
            if frame.usesImage {
                at(frame.housing) { Image("AMSHousing").resizable() }
            } else {
                housing(frame)
            }
            ForEach(Array(zip(unit.slots, frame.spools).enumerated()), id: \.offset) { _, pair in
                slotView(ref: AMSSlotRef(amsID: unit.id, slot: pair.0.id), spool: pair.0, rect: pair.1, frame: frame)
            }
            if frame.usesImage {
                housingImagePart(frame, from: 0, to: AMSSceneLayout.housingLidBottom).opacity(0.45)
                housingImagePart(frame, from: AMSSceneLayout.housingFrontTop, to: 1)
            } else {
                frontPanel(frame)
            }
            ForEach(Array(zip(unit.slots, frame.spools).enumerated()), id: \.offset) { _, pair in
                slotCaption(ref: AMSSlotRef(amsID: unit.id, slot: pair.0.id), spool: pair.0, rect: pair.1, frame: frame,
                            label: AMSVisual.slotLabel(unit: unit, slot: pair.0.id))
            }
            ForEach(Array(zip(unit.slots, frame.spools).enumerated()), id: \.offset) { _, pair in
                if selectedSlot == AMSSlotRef(amsID: unit.id, slot: pair.0.id) { selectionRing(pair.1, frame) }
            }
            at(frame.pill) { pill(unit) }
        }
        .accessibilityHidden(true)
    }

    /// The external spool drawn large in the housing area, like one AMS slot.
    private func externalView(_ spool: AMSStatus.Spool, _ frame: AMSSceneLayout.UnitFrame) -> some View {
        ZStack {
            housing(frame)
            if let rect = frame.spools.first {
                slotView(ref: AMSSlotRef(amsID: spool.id, slot: 0), spool: spool, rect: rect, frame: frame)
                frontPanel(frame)
                slotCaption(ref: AMSSlotRef(amsID: spool.id, slot: 0), spool: spool, rect: rect, frame: frame, label: String(localized: "Ext"))
                if selectedSlot == AMSSlotRef(amsID: spool.id, slot: 0) { selectionRing(rect, frame) }
            }
        }
        .accessibilityHidden(true)
    }

    private func isActive(_ ref: AMSSlotRef) -> Bool {
        ref.amsID >= 254 ? activeTray?.amsID == ref.amsID : activeTray == TrayRef(amsID: ref.amsID, slot: ref.slot)
    }

    /// Lower part of the housing in front of the spools; carries the slot labels.
    private func frontPanel(_ frame: AMSSceneLayout.UnitFrame) -> some View {
        let rect = CGRect(x: frame.housing.minX, y: frame.panelTop, width: frame.housing.width, height: frame.housing.maxY - frame.panelTop)
        return at(rect) {
            UnevenRoundedRectangle(cornerRadii: .init(topLeading: 3, bottomLeading: 6, bottomTrailing: 6, topTrailing: 3))
                .fill(Color.black.opacity(0.6))
                .overlay(alignment: .top) { Rectangle().fill(Color.white.opacity(0.14)).frame(height: 1) }
        }
    }

    /// Slot label on the front panel, with an eye for a spool the printer read (RFID) or a pencil for one set by hand.
    private func slotCaption(ref: AMSSlotRef, spool: AMSStatus.Spool, rect: CGRect, frame: AMSSceneLayout.UnitFrame, label: String) -> some View {
        let active = isActive(ref)
        let panelTop = frame.panelTop
        return VStack(spacing: isLarge ? 4 : 1) {
            Text(label)
                .font(.system(size: isSolo ? 24 : isLarge ? 14 : 10, weight: active ? .bold : .medium))
                .foregroundStyle(active ? AMSScenePalette.teal : (spool.isEmpty ? AMSScenePalette.muted : AMSScenePalette.text))
                .lineLimit(1).minimumScaleFactor(0.6)
            // Also for an empty slot (hidden), so every label gets the same room and size.
            Image(systemName: spool.remainPercent != nil ? "eye" : "pencil")
                .font(.system(size: isSolo ? 18 : isLarge ? 11 : 8))
                .foregroundStyle(AMSScenePalette.text.opacity(0.8))
                .opacity(spool.isEmpty ? 0 : 1)
        }
        .shadow(color: .black.opacity(0.6), radius: 2)
        .frame(width: rect.width, height: frame.housing.maxY - panelTop)
        .position(x: rect.midX, y: (panelTop + frame.housing.maxY) / 2)
    }

    private func slotView(ref: AMSSlotRef, spool: AMSStatus.Spool, rect: CGRect, frame: AMSSceneLayout.UnitFrame) -> some View {
        let active = isActive(ref)
        return ZStack {
            if let label = FilamentName.short(spool) {
                Text(label).font((isSolo ? Font.title3 : isLarge ? Font.footnote : Font.caption2).weight(.semibold))
                    .foregroundStyle(active ? AMSScenePalette.teal : AMSScenePalette.text)
                    .lineLimit(1).minimumScaleFactor(0.45)
                    .frame(width: rect.width * 0.86).position(x: rect.midX, y: AMSSceneLayout.labelTop + (isSolo ? 3 : 7))
            }
            if let remain = spool.remainPercent, !spool.isEmpty {
                Capsule().fill(Color.white.opacity(0.15)).frame(width: rect.width - (isSolo ? 24 : 8), height: isSolo ? 6 : 4)
                    .overlay(alignment: .leading) {
                        Capsule().fill(Self.swatch(spool)).frame(width: (rect.width - (isSolo ? 24 : 8)) * CGFloat(remain) / 100)
                    }
                    .position(x: rect.midX, y: AMSSceneLayout.labelTop + (isSolo ? 22 : 17))
            }
            at(rect) { AMSSpoolArt(spool: spool, isActive: active) }
        }
    }

    /// Ring around the whole column of the selected slot, spool and label, drawn over the lid and the front.
    private func selectionRing(_ rect: CGRect, _ frame: AMSSceneLayout.UnitFrame) -> some View {
        let column = CGRect(x: rect.minX - 2, y: rect.minY - 4, width: rect.width + 4, height: frame.housing.maxY - 3 - (rect.minY - 4))
        return at(column) { RoundedRectangle(cornerRadius: 10).strokeBorder(AMSScenePalette.teal, lineWidth: 2.5) }
    }

    private func pill(_ unit: AMSStatus.Unit) -> some View {
        let drying = unit.dryingMinutesLeft != nil
        // Drop filled to the humidity: the percentage, or the level letter (A dry ... E wet) as a fifth.
        let level = unit.humidityPercent.map { Double($0) / 100 } ?? unit.humidityLevel.map { Double($0) / 5 } ?? 0
        return VStack(spacing: isLarge ? 6 : 3) {
            let size: CGFloat = isSolo ? 30 : isLarge ? 22 : 14
            ZStack {
                Image(systemName: "drop.fill").resizable().scaledToFit().foregroundStyle(AMSScenePalette.drop)
                    .mask(alignment: .bottom) { Rectangle().frame(height: size * min(max(level, 0.15), 1)) }
                Image(systemName: "drop").resizable().scaledToFit().fontWeight(.semibold).foregroundStyle(AMSScenePalette.drop)
            }
            .frame(width: size * 0.75, height: size)
            if let text = AMSVisual.humidityText(unit) {
                Text(text).font(.system(size: isSolo ? 17 : isLarge ? 13 : 10, weight: .semibold)).foregroundStyle(AMSScenePalette.text)
                    .lineLimit(1).minimumScaleFactor(0.7)
            }
            if drying {
                Rectangle().fill(Color.white.opacity(0.18)).frame(height: 1).padding(.horizontal, 4)
                Image(systemName: "sun.max.fill")
                    .font(.system(size: isSolo ? 22 : isLarge ? 16 : 11))
                    .foregroundStyle(AMSScenePalette.heat)
            }
        }
        .monospacedDigit()
        .padding(.vertical, 8)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(AMSScenePalette.pill, in: .capsule)
        .overlay { Capsule().strokeBorder(Color.white.opacity(0.16), lineWidth: 1) }
    }

    // MARK: Toolhead

    /// The printhead image; the feed lines end on its inlets, and the nozzle that prints gets a teal dot under its tip.
    private func toolhead(_ l: AMSSceneLayout) -> some View {
        let head = CGRect(x: l.midX - AMSSceneLayout.headWidth / 2, y: l.toolTop, width: AMSSceneLayout.headWidth,
                          height: AMSSceneLayout.headHeight)
        let shown = extruders.filter { dual || $0.id == 0 }
        return ZStack {
            at(head) { Image("Toolhead").resizable() }
            ForEach(shown.filter(\.isActive)) { extruder in
                let fraction = extruder.id == 1 && dual ? AMSSceneLayout.nozzleLeft : AMSSceneLayout.nozzleRight
                Circle().fill(AMSScenePalette.teal)
                    .frame(width: 6, height: 6)
                    .shadow(color: AMSScenePalette.teal, radius: 4)
                    .position(x: head.minX + head.width * fraction, y: head.maxY + 4)
            }
        }
        .accessibilityHidden(true)
    }

    // MARK: Tap + VoiceOver targets

    private func targets(_ l: AMSSceneLayout) -> some View {
        // Offset (not position) so each target keeps its own frame for hit-testing instead of filling the scene.
        ZStack(alignment: .topLeading) {
            ForEach(shown, id: \.id) { item in
                if let frame = l.units.first(where: { $0.id == item.id }) {
                    if let unit = item.unit { unitTargets(unit, frame) } else if let spool = item.external, let rect = frame.spools.first {
                        slotTarget(ref: AMSSlotRef(amsID: spool.id, slot: 0), spool: spool, rect: rect, frame: frame,
                                   name: AMSVisual.externalLabel(spool.id, count: dual ? 2 : 1))
                    }
                }
            }
        }
    }

    @ViewBuilder
    private func unitTargets(_ unit: AMSStatus.Unit, _ frame: AMSSceneLayout.UnitFrame) -> some View {
        let hit = CGRect(x: frame.housing.minX, y: AMSSceneLayout.captionY - 6, width: frame.housing.width,
                         height: max(frame.housing.maxY - AMSSceneLayout.captionY + 6, Size.touchTarget))
        wrap(.unit(unitID: unit.id), AnyView(
            Color.clear.frame(width: hit.width, height: hit.height).contentShape(.rect)
                .accessibilityLabel(isSolo ? AMSNaming.title(for: unit, in: ams.units) : AMSUnitSelection.accessibilityLabel(unit, dual: dual))
                .accessibilityAddTraits(isSolo ? .isHeader : [])))
            .offset(x: hit.minX, y: hit.minY)
        ForEach(Array(zip(unit.slots, frame.spools).enumerated()), id: \.offset) { _, pair in
            let name = unit.id >= 128 ? AMSNaming.title(for: unit, in: ams.units) : String(localized: "Slot \(AMSVisual.slotLabel(unit: unit, slot: pair.0.id))")
            slotTarget(ref: AMSSlotRef(amsID: unit.id, slot: pair.0.id), spool: pair.0, rect: pair.1, frame: frame, name: name)
        }
        wrap(.humidity(unitID: unit.id), AnyView(
            Color.clear.frame(width: frame.pill.width, height: frame.pill.height).contentShape(.rect)
                .accessibilityLabel(humidityLabel(unit))))
            .offset(x: frame.pill.minX, y: frame.pill.minY)
    }

    private func slotTarget(ref: AMSSlotRef, spool: AMSStatus.Spool, rect: CGRect, frame: AMSSceneLayout.UnitFrame, name: String) -> some View {
        let target = CGRect(x: rect.minX, y: AMSSceneLayout.labelTop, width: rect.width, height: frame.housing.maxY - AMSSceneLayout.labelTop)
        let isActive = ref.amsID >= 254 ? activeTray?.amsID == ref.amsID : activeTray == TrayRef(amsID: ref.amsID, slot: ref.slot)
        return wrap(.slot(ref), AnyView(
            Color.clear.frame(width: target.width, height: target.height).contentShape(.rect)
                .accessibilityLabel(AMSVisual.accessibilityLabel(name: name, spool: spool, isActive: isActive) + selectedSuffix(ref.amsID, ref.slot))
                .accessibilityAddTraits(selectedSlot == ref ? .isSelected : [])))
            .offset(x: target.minX, y: target.minY)
    }

    private func selectedSuffix(_ amsID: Int, _ slot: Int) -> String {
        selectedSlot == AMSSlotRef(amsID: amsID, slot: slot) ? ", \(String(localized: "selected"))" : ""
    }

    private func humidityLabel(_ unit: AMSStatus.Unit) -> String {
        var parts = [String(localized: "Humidity of \(AMSNaming.title(for: unit, in: ams.units))")]
        if let h = unit.humidityPercent { parts.append(String(localized: "\(h) percent")) }
        if let t = unit.temperature { parts.append(String(localized: "\(t.formatted(.number.precision(.fractionLength(0)))) degrees")) }
        if let d = AMSVisual.dryingText(unit) { parts.append(d) }
        return parts.joined(separator: ", ")
    }
}
