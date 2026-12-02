import SwiftUI

/// Start drying for one AMS unit: filament, temperature and duration within what the bridge accepts.
struct DryingSheet: View {
    let unit: AMSStatus.Unit
    let title: String
    let isBusy: Bool
    let onStart: (_ filament: String, _ temp: Int, _ hours: Int) async -> Bool
    @Environment(\.dismiss) private var dismiss

    @State private var filament: String
    @State private var temp: Int
    @State private var hours = DryingLimits.defaultHours

    private let limits: DryingLimits

    init(unit: AMSStatus.Unit, title: String, isBusy: Bool,
         onStart: @escaping (String, Int, Int) async -> Bool) {
        self.unit = unit
        self.title = title
        self.isBusy = isBusy
        self.onStart = onStart
        let limits = DryingLimits(unit: unit)
        self.limits = limits
        let filament = limits.suggestedFilament
        _filament = State(initialValue: filament)
        _temp = State(initialValue: limits.defaultTemp(for: filament))
    }

    private var maxTemp: Int { limits.maxTemp(for: filament) ?? DryingLimits.minTemp }
    private var tempRange: ClosedRange<Int> { DryingLimits.minTemp...max(DryingLimits.minTemp, maxTemp) }
    private var issue: DryingLimits.Issue? { limits.issue(filament: filament, temp: temp) }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    Picker("Filament", selection: $filament) {
                        ForEach(DryingLimits.filaments, id: \.self) { Text($0).tag($0) }
                    }
                    Stepper(value: $temp, in: tempRange, step: DryingLimits.tempStep) {
                        LabeledContent("Temperature", value: "\(temp)°")
                    }
                    Stepper(value: $hours, in: DryingLimits.hours) {
                        LabeledContent("Duration", value: String(localized: "\(hours) hours"))
                    }
                } footer: {
                    Text("Maximum \(maxTemp)° for \(filament) in \(title).")
                }
                if let issue {
                    Section { StatusBanner(role: .warning, message: issue.text) }
                        .listRowInsets(EdgeInsets())
                        .listRowBackground(Color.clear)
                }
                Section {
                    Button {
                        Task {
                            if await onStart(filament, temp, hours) { dismiss() }
                        }
                    } label: {
                        Label("Start drying", systemImage: "sun.max")
                            .frame(maxWidth: .infinity, minHeight: Size.touchTarget)
                    }
                    .disabled(issue != nil || isBusy)
                }
            }
            .navigationTitle("Drying: \(title)")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
            }
            .onChange(of: filament) { _, new in temp = min(temp, limits.maxTemp(for: new) ?? temp) }
        }
        .presentationDetents([.medium, .large])
    }
}
