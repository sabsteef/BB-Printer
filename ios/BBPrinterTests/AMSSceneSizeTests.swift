import CoreGraphics
import Testing
@testable import BBPrinter

/// The spools fill their slot: the housing is only as tall as the slot width needs, capped at the large height.
@Suite struct AMSSceneSizeTests {
    private func units(_ perSide: Int) -> [AMSSceneLayout.UnitSpec] {
        [.init(id: 0, slotCount: perSide, isHighTemp: false, side: .left),
         .init(id: 1, slotCount: perSide, isHighTemp: false, side: .right)]
    }

    @Test func spoolHeightFollowsSlotWidth() {
        let narrow = AMSSceneLayout(width: 360, units: units(4), large: true, dual: true)
        let wide = AMSSceneLayout(width: 700, units: units(4), large: true, dual: true)
        #expect(narrow.spoolHeight < wide.spoolHeight)
        #expect(wide.spoolHeight <= AMSSceneLayout.spoolHeight(large: true))
        #expect(narrow.height < wide.height)
    }

    /// A drawn housing (HT) fills its slot; a four-slot unit uses the housing image with its spools in the compartments.
    @Test func spoolImageFillsMostOfTheSlot() throws {
        let drawn = AMSSceneLayout(width: 360, units: [.init(id: 0, slotCount: 3, isHighTemp: false, side: .left),
                                                       .init(id: 1, slotCount: 3, isHighTemp: false, side: .right)], large: true, dual: true)
        let slot = try #require(drawn.units.first?.spools.first)
        #expect(drawn.units.allSatisfy { !$0.usesImage })
        #expect(slot.height * AMSSceneLayout.spoolAspect / slot.width > 0.85)
        let ams = AMSSceneLayout(width: 360, units: units(4), large: true, dual: true)
        let unit = try #require(ams.units.first)
        #expect(unit.usesImage && unit.spools.count == 4)
        #expect(abs(unit.housing.width / unit.housing.height - AMSSceneLayout.housingImageAspect) < 0.01)
        #expect(unit.spools.allSatisfy { unit.housing.contains($0) })
        #expect(unit.panelTop > unit.spools[0].minY && unit.panelTop < unit.housing.maxY)
    }

    @Test func `solo draws one unit within the width, larger than the overview`() {
        for slots in [1, 4, 8] {
            let spec = [AMSSceneLayout.UnitSpec(id: 0, slotCount: slots, isHighTemp: slots == 1, side: .right)]
            let solo = AMSSceneLayout(width: 360, units: spec, large: true, solo: true)
            let unit = try! #require(solo.units.first)
            #expect(unit.housing.minX >= 0 && unit.pill.maxX <= 360)
            let overview = AMSSceneLayout(width: 360, units: spec, large: true, dual: true)
            #expect(solo.spoolHeight >= overview.spoolHeight)
        }
    }

    @Test func `only keeps the one unit and drops the external spools`() {
        let spool = AMSStatus.Spool(id: 0, material: "PLA", subBrand: nil, colorHex: nil, remainPercent: nil)
        let units = [0, 1].map { AMSStatus.Unit(id: $0, humidityPercent: nil, temperature: nil, dryingMinutesLeft: nil, slots: [spool]) }
        let ams = AMSStatus(units: units, externalSpools: [AMSStatus.Spool(id: 255, material: nil, subBrand: nil, colorHex: nil, remainPercent: nil)])
        let solo = ams.only(unitID: 1)
        #expect(solo.units.map(\.id) == [1] && solo.externalSpools.isEmpty)
        #expect(AMSUnitSelection.Route(unitID: 1, solo: true) != AMSUnitSelection.Route(unitID: 1))
    }
}
