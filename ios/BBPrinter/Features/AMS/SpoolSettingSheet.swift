import SwiftUI

/// Tell the printer what is on a spool without an RFID chip: material, colour and nozzle range.
struct SpoolSettingSheet: View {
    let ref: AMSSlotRef
    let title: String
    let spool: AMSStatus.Spool?
    /// The slicer's filament presets: the profiles a spool can be set to.
    let presets: [SlicerPreset]
    let isBusy: Bool
    /// Why the bridge refused the last save; shown in the sheet, which covers the screen's own message.
    let failure: String?
    let onSave: (AMSAction.SlotSet) async -> Bool
    @Environment(\.dismiss) private var dismiss
    @Environment(\.self) private var environment

    @State private var material: String
    /// Filament id of the chosen profile; nil = the bridge's generic setting for the material.
    @State private var profileID: String?
    @State private var color: Color
    @State private var tempMin: Int
    @State private var tempMax: Int

    init(ref: AMSSlotRef, title: String, spool: AMSStatus.Spool?, presets: [SlicerPreset] = [], isBusy: Bool, failure: String?,
         onSave: @escaping (AMSAction.SlotSet) async -> Bool) {
        self.ref = ref
        self.title = title
        self.spool = spool
        self.presets = presets
        self.isBusy = isBusy
        self.failure = failure
        self.onSave = onSave
        let materials = SpoolSettingLimits.materials(amsID: ref.amsID)
        let current = spool?.material?.uppercased()
        let material = current.flatMap { materials.contains($0) ? $0 : nil } ?? "PLA"
        _material = State(initialValue: material)
        _profileID = State(initialValue: SpoolSettingLimits.infoIdx(material: material, spool: spool))
        _color = State(initialValue: Color(rgbaHex: spool?.colorHex) ?? .white)
        let range = SpoolSettingLimits.initialRange(material: material, current: material == current ? spool?.nozzleRange : nil)
        _tempMin = State(initialValue: range.lowerBound)
        _tempMax = State(initialValue: range.upperBound)
    }

    private var cap: Int { SpoolSettingLimits.cap(for: material) }
    private var profiles: [SpoolSettingLimits.Profile] { SpoolSettingLimits.profiles(material: material, presets: presets) }
    private var isValid: Bool { tempMin <= tempMax && SpoolSettingLimits.isValid(tempMin...tempMax, material: material) }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    Picker("Material", selection: $material) {
                        ForEach(SpoolSettingLimits.materials(amsID: ref.amsID), id: \.self) { Text($0).tag($0) }
                    }
                    Picker("Filament", selection: $profileID) {
                        Text("Standard for \(material)").tag(String?.none)
                        ForEach(profiles) { Text($0.name).tag(String?.some($0.filamentID)) }
                        if let profileID, !profiles.contains(where: { $0.filamentID == profileID }) {
                            Text(FilamentName.generic[profileID] ?? profileID).tag(String?.some(profileID))
                        }
                    }
                    ColorPicker("Colour", selection: $color, supportsOpacity: false)
                }
                Section {
                    Stepper(value: $tempMin, in: SpoolSettingLimits.lowestRange(highest: tempMax), step: SpoolSettingLimits.tempStep) {
                        LabeledContent("Lowest", value: "\(tempMin)°")
                    }
                    .accessibilityValue(Text("\(tempMin) degrees Celsius"))
                    Stepper(value: $tempMax, in: SpoolSettingLimits.highestRange(lowest: tempMin, material: material), step: SpoolSettingLimits.tempStep) {
                        LabeledContent("Highest", value: "\(tempMax)°")
                    }
                    .accessibilityValue(Text("\(tempMax) degrees Celsius"))
                } header: {
                    Text("Nozzle temperature")
                } footer: {
                    Text("At most \(cap)° for \(material), with at most \(SpoolSettingLimits.maxSpan)° between lowest and highest.")
                }
                if let failure {
                    Section { StatusBanner(role: .warning, message: failure) }
                        .listRowInsets(EdgeInsets())
                        .listRowBackground(Color.clear)
                }
                Section {
                    Button {
                        Task { if await onSave(action) { dismiss() } }
                    } label: {
                        Label("Save", systemImage: "checkmark")
                            .frame(maxWidth: .infinity, minHeight: Size.touchTarget)
                    }
                    .disabled(!isValid || isBusy)
                }
            }
            .navigationTitle("Spool \(title)")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
            }
            .onChange(of: material) { _, new in
                profileID = nil
                let range = SpoolSettingLimits.clamped(tempMin...tempMax, material: new)
                tempMin = range.lowerBound
                tempMax = range.upperBound
            }
            .onChange(of: profileID) { _, new in
                guard let profile = profiles.first(where: { $0.filamentID == new }),
                      let range = SpoolSettingLimits.range(for: profile, material: material) else { return }
                tempMin = range.lowerBound
                tempMax = range.upperBound
            }
        }
        .presentationDetents([.medium, .large])
    }

    private var action: AMSAction.SlotSet {
        let c = color.resolve(in: environment)
        return AMSAction.SlotSet(amsID: ref.amsID, slotID: ref.slot, trayType: material,
                                 color: SpoolSettingLimits.hex(red: Double(c.red), green: Double(c.green), blue: Double(c.blue), alpha: 1),
                                 tempMin: tempMin, tempMax: tempMax,
                                 infoIdx: profileID)
    }
}
