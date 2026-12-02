import Testing
@testable import PrintBridge

@Suite struct AMSUnitSelectionTests {
    private func unit(_ id: Int, attach: Int? = nil, type: Int? = 1) -> AMSStatus.Unit {
        AMSStatus.Unit(id: id, humidityPercent: nil, temperature: nil, dryingMinutesLeft: nil, slots: [], typeCode: type, extruderAttach: attach)
    }

    @Test func `resolve uses requested unit else first`() {
        let units = [unit(0, attach: 1), unit(1, attach: 0)]
        #expect(AMSUnitSelection.resolve(1, in: units) == 1)
        #expect(AMSUnitSelection.resolve(nil, in: units) == 0)
        #expect(AMSUnitSelection.resolve(7, in: units) == 0)
        #expect(AMSUnitSelection.resolve(0, in: []) == nil)
    }

    @Test func `targets map to their unit`() {
        let units = [unit(0), unit(1)]
        #expect(AMSUnitSelection.unitID(for: .unit(unitID: 1), in: units) == 1)
        #expect(AMSUnitSelection.unitID(for: .humidity(unitID: 0), in: units) == 0)
        #expect(AMSUnitSelection.unitID(for: .slot(AMSSlotRef(amsID: 1, slot: 3)), in: units) == 1)
        #expect(AMSUnitSelection.unitID(for: .slot(AMSSlotRef(amsID: 254, slot: 0)), in: units) == nil)
    }

    @Test func `titles and accessibility`() {
        let left = unit(0, attach: 1), right = unit(1, attach: 0)
        #expect(AMSUnitSelection.segmentTitle(left, dual: true) == "A · Left")
        #expect(AMSUnitSelection.segmentTitle(right, dual: true) == "B · Right")
        #expect(AMSUnitSelection.segmentTitle(left, dual: false) == "A")
        #expect(AMSUnitSelection.accessibilityLabel(left, dual: true) == "AMS A, left, open")
        #expect(AMSUnitSelection.accessibilityLabel(right, dual: true) == "AMS B, right, open")
    }
}
