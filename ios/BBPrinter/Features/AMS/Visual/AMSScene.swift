import SwiftUI

/// Identifies a slot: AMS unit id (or 254/255 for external) and slot id.
struct AMSSlotRef: Hashable {
    let amsID: Int
    let slot: Int
}

/// What a tap on the illustration hits.
enum AMSSceneTarget: Hashable {
    case slot(AMSSlotRef)
    case humidity(unitID: Int)
    /// The housing / caption area (behind the spools).
    case unit(unitID: Int)
}

/// Housing with an arched top and a darker base strip.
private nonisolated struct HousingShape: Shape {
    func path(in rect: CGRect) -> Path {
        Path(roundedRect: rect, cornerRadii: RectangleCornerRadii(topLeading: 16, bottomLeading: 6, bottomTrailing: 6, topTrailing: 16))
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
    /// A unit requested from outside (dashboard link, tab tap): its side switches to it.
    var selectedUnitID: Int?
    /// Unit drawn with a highlight outline (detail screen).
    var highlightedUnitID: Int?
    /// Spool drawn with a teal selection ring (detail screen).
    var selectedSlot: AMSSlotRef?
    /// Reports what each half draws, on appear and whenever it changes (detail screen).
    var onShownChange: ((AMSSceneTabs.Shown) -> Void)?
    /// Called after a chip tap (detail screen).
    var onSelectTab: ((AMSSceneLayout.Side, AMSSceneTabs.Item) -> Void)?
    @ViewBuilder let wrap: (AMSSceneTarget, AnyView) -> Wrap
    @State private var picked: [AMSSceneLayout.Side: AMSSceneTabs.Item] = [:]

    init(ams: AMSStatus, activeTray: TrayRef?, extruders: [PrinterStatus.Extruder], nozzleDiameter: String? = nil, isLarge: Bool = false,
         selectedUnitID: Int? = nil, highlightedUnitID: Int? = nil, selectedSlot: AMSSlotRef? = nil,
         onShownChange: ((AMSSceneTabs.Shown) -> Void)? = nil,
         onSelectTab: ((AMSSceneLayout.Side, AMSSceneTabs.Item) -> Void)? = nil,
         @ViewBuilder wrap: @escaping (AMSSceneTarget, AnyView) -> Wrap) {
        self.ams = ams; self.activeTray = activeTray; self.extruders = extruders; self.nozzleDiameter = nozzleDiameter
        self.isLarge = isLarge; self.selectedUnitID = selectedUnitID; self.highlightedUnitID = highlightedUnitID; self.selectedSlot = selectedSlot
        self.onShownChange = onShownChange
        self.onSelectTab = onSelectTab; self.wrap = wrap
    }

    private typealias Side = AMSSceneLayout.Side
    private typealias Item = AMSSceneTabs.Item

    private var dual: Bool { extruders.count >= 2 }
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
        }, large: isLarge, dual: dual)
    }

    var body: some View {
        // The housing height follows the slot width, so the scene height depends on the real width.
        let height = layout(width: sceneWidth).height
        GeometryReader { geo in
            let l = layout(width: geo.size.width)
            ZStack(alignment: .topLeading) {
                RoundedRectangle(cornerRadius: Radius.card).fill(AMSScenePalette.surface)
                    .overlay { RoundedRectangle(cornerRadius: Radius.card).strokeBorder(Color.white.opacity(0.08), lineWidth: 1) }
                lines(l)
                ForEach(shown, id: \.id) { item in
                    if let frame = l.units.first(where: { $0.id == item.id }) {
                        if let unit = item.unit { unitView(unit, frame, l) } else if let spool = item.external { externalView(spool, frame) }
                    }
                }
                toolhead(l)
                chips(l)
                targets(l)
            }
        }
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { sceneWidth = $0 }
        .frame(height: height)
        .dynamicTypeSize(...DynamicTypeSize.xLarge)
        .onAppear { adopt(selectedUnitID); onShownChange?(shownItems) }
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
                ScrollViewReader { proxy in
                    ScrollView(.horizontal, showsIndicators: false) {
                        HStack(spacing: AMSSceneLayout.chipGap) {
                            ForEach(Array(zip(items, frames).enumerated()), id: \.offset) { _, pair in chip(pair.0, width: pair.1.width, side: side) }
                        }
                    }
                    .frame(width: region.upperBound - region.lowerBound, height: AMSSceneLayout.tabsHeight)
                    .onAppear { proxy.scrollTo(selection(side)) }
                    .onChange(of: selection(side)) { _, item in withAnimation { proxy.scrollTo(item) } }
                }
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
                Text(AMSSceneTabs.title(item, in: ams))
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(isSelected ? Color.accentColor : AMSScenePalette.muted)
                    .lineLimit(1).minimumScaleFactor(0.6)
                    .frame(width: width, height: AMSSceneLayout.chipHeight)
                    .background(isSelected ? Color.accentColor.opacity(0.22) : AMSScenePalette.pill, in: .capsule)
                    .overlay { Capsule().strokeBorder(isSelected ? Color.accentColor.opacity(0.7) : Color.white.opacity(0.1), lineWidth: 1) }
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
                p.addLine(to: CGPoint(x: nx, y: l.toolTop + 4))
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

    private func housing(_ frame: AMSSceneLayout.UnitFrame, highlighted: Bool) -> some View {
        at(frame.housing) {
            ZStack(alignment: .bottom) {
                HousingShape().fill(AMSScenePalette.housing)
                Rectangle().fill(AMSScenePalette.base).frame(height: AMSSceneLayout.baseHeight)
            }
            .clipShape(HousingShape())
            .overlay {
                HousingShape().stroke(highlighted ? AMSScenePalette.teal : Color.white.opacity(0.08), lineWidth: highlighted ? 2 : 1)
            }
        }
    }

    private func unitView(_ unit: AMSStatus.Unit, _ frame: AMSSceneLayout.UnitFrame, _ l: AMSSceneLayout) -> some View {
        ZStack {
            housing(frame, highlighted: unit.id == highlightedUnitID)
            ForEach(Array(zip(unit.slots, frame.spools).enumerated()), id: \.offset) { _, pair in
                slotView(ref: AMSSlotRef(amsID: unit.id, slot: pair.0.id), spool: pair.0, rect: pair.1, frame: frame,
                         label: AMSVisual.slotLabel(unit: unit, slot: pair.0.id))
            }
            at(frame.pill) { pill(unit) }
        }
        .accessibilityHidden(true)
    }

    /// The external spool drawn large in the housing area, like one AMS slot.
    private func externalView(_ spool: AMSStatus.Spool, _ frame: AMSSceneLayout.UnitFrame) -> some View {
        ZStack {
            housing(frame, highlighted: false)
            if let rect = frame.spools.first {
                slotView(ref: AMSSlotRef(amsID: spool.id, slot: 0), spool: spool, rect: rect, frame: frame, label: String(localized: "Ext"))
            }
        }
        .accessibilityHidden(true)
    }

    private func slotView(ref: AMSSlotRef, spool: AMSStatus.Spool, rect: CGRect, frame: AMSSceneLayout.UnitFrame, label: String) -> some View {
        let active = ref.amsID >= 254 ? activeTray?.amsID == ref.amsID : activeTray == TrayRef(amsID: ref.amsID, slot: ref.slot)
        return ZStack {
            if let material = spool.material {
                Text(material).font(.caption2.weight(.bold))
                    .foregroundStyle(active ? AMSScenePalette.teal : AMSScenePalette.text)
                    .lineLimit(1).minimumScaleFactor(0.45)
                    .frame(width: rect.width - 2).position(x: rect.midX, y: AMSSceneLayout.labelTop + 7)
            }
            if let remain = spool.remainPercent, !spool.isEmpty {
                Capsule().fill(Color.white.opacity(0.15)).frame(width: rect.width - 8, height: 4)
                    .overlay(alignment: .leading) {
                        Capsule().fill(AMSScenePalette.teal).frame(width: (rect.width - 8) * CGFloat(remain) / 100)
                    }
                    .position(x: rect.midX, y: AMSSceneLayout.labelTop + 17)
            }
            at(rect) { AMSSpoolArt(spool: spool, isActive: active) }
            if selectedSlot == ref { selectionRing(rect.insetBy(dx: -3, dy: -3)) }
            Text(label)
                .font(.caption2.weight(active ? .bold : .medium))
                .foregroundStyle(active ? AMSScenePalette.teal : (spool.isEmpty ? AMSScenePalette.dim : AMSScenePalette.text))
                .lineLimit(1).minimumScaleFactor(0.6)
                .frame(width: rect.width).position(x: rect.midX, y: frame.housing.maxY - AMSSceneLayout.baseHeight / 2)
        }
    }

    private func selectionRing(_ rect: CGRect) -> some View {
        at(rect) { RoundedRectangle(cornerRadius: 8).strokeBorder(AMSScenePalette.teal, lineWidth: 2.5) }
    }

    private func pill(_ unit: AMSStatus.Unit) -> some View {
        VStack(spacing: 2) {
            Image(systemName: unit.dryingMinutesLeft != nil ? "sun.max.fill" : "drop.fill")
                .font(.system(size: 10))
                .foregroundStyle(unit.dryingMinutesLeft != nil ? AMSScenePalette.amber : AMSScenePalette.drop)
            if let text = AMSVisual.humidityText(unit) {
                Text(text).font(.caption2.weight(.semibold)).foregroundStyle(AMSScenePalette.text)
                    .lineLimit(1).minimumScaleFactor(0.5)
            }
            if let temp = unit.temperature {
                Text("\(temp.formatted(.number.precision(.fractionLength(0))))°").font(.caption2).foregroundStyle(AMSScenePalette.muted)
                    .lineLimit(1).minimumScaleFactor(0.5)
            }
        }
        .monospacedDigit()
        .padding(.vertical, 6)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(AMSScenePalette.pill, in: .capsule)
        .overlay { Capsule().strokeBorder(Color.white.opacity(0.1), lineWidth: 1) }
    }

    // MARK: Toolhead

    private func toolhead(_ l: AMSSceneLayout) -> some View {
        let headRect = CGRect(x: l.midX - AMSSceneLayout.headWidth / 2, y: l.toolTop, width: AMSSceneLayout.headWidth, height: AMSSceneLayout.headHeight)
        return ZStack {
            at(headRect) { RoundedRectangle(cornerRadius: 6).fill(AMSScenePalette.color(0x39404A)) }
            ForEach(extruders.filter { dual || $0.id == 0 }) { extruder in
                let side: AMSSceneLayout.Side = extruder.id == 1 ? .left : .right
                let x = l.nozzleX(dual ? side : .right, dual: dual)
                let color = extruder.isActive ? AMSScenePalette.teal : AMSScenePalette.color(0x707884)
                NozzleShape().fill(color)
                    .frame(width: 16, height: AMSSceneLayout.nozzleHeight)
                    .position(x: x, y: l.toolTop + 6 + AMSSceneLayout.nozzleHeight / 2)
                let label = [nozzleDiameter, "\(extruder.temperature.current.formatted(.number.precision(.fractionLength(0))))°"]
                    .compactMap { $0 }.joined(separator: " · ")
                Text(label).font(.caption2).monospacedDigit()
                    .foregroundStyle(extruder.isActive ? AMSScenePalette.teal : AMSScenePalette.muted)
                    .lineLimit(1).minimumScaleFactor(0.6)
                    .frame(width: 64, alignment: side == .left && dual ? .trailing : .leading)
                    .position(x: side == .left && dual ? headRect.minX - 4 - 32 : headRect.maxX + 4 + 32, y: l.toolTop + 14)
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
                .accessibilityLabel(AMSUnitSelection.accessibilityLabel(unit, dual: dual))))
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
