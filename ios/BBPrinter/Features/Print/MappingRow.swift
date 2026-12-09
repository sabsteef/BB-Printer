import SwiftUI

/// One plate filament, an arrow, and the spool chosen for it.
struct MappingRow: View {
    let row: MappingRowState
    let model: PrintSheetModel

    var body: some View {
        VStack(alignment: .leading, spacing: Spacing.s) {
            HStack(spacing: Spacing.m) {
                swatch(row.filament.rgb.map { Color(red: $0.red, green: $0.green, blue: $0.blue) } ?? .clear)
                VStack(alignment: .leading, spacing: Spacing.xxs) {
                    (row.filament.type.isEmpty ? Text("Unknown") : Text(verbatim: row.filament.type)).font(Typography.cardTitle)
                    Text(detail).font(Typography.meta).foregroundStyle(.secondary)
                }
                Spacer(minLength: Spacing.s)
                Image(systemName: "arrow.right").foregroundStyle(.secondary).accessibilityHidden(true)
                picker
            }
            ForEach(model.warnings(for: row), id: \.self) { text in
                Label(text, systemImage: StatusRole.warning.symbol)
                    .font(Typography.meta)
                    .foregroundStyle(StatusRole.warning.foreground)
            }
        }
        .accessibilityElement(children: .contain)
    }

    /// Grams and extruder under the filament name, e.g. "12 g · Extruder Right".
    private var detail: String {
        var parts: [String] = []
        if row.filament.usedGrams > 0 { parts.append(FilesFormat.weight(grams: row.filament.usedGrams)) }
        if let name = PrintRules.extruderName(row.filament.extruder) { parts.append(String(localized: "Extruder \(name)")) }
        return parts.joined(separator: " · ")
    }

    private var picker: some View {
        Menu {
            ForEach(model.options(for: row), id: \.tray.key) { option in
                Button {
                    model.setTray(option.tray.key, forFilament: row.id)
                } label: {
                    if row.tray == option.tray.key {
                        Label(title(option.tray, block: option.block), systemImage: "checkmark")
                    } else {
                        Text(title(option.tray, block: option.block))
                    }
                }
                .disabled(option.block != nil)
            }
        } label: {
            HStack(spacing: Spacing.s) {
                if let tray = model.tray(for: row.tray) {
                    swatch(Color(rgbaHex: tray.colorHex) ?? .clear)
                    VStack(alignment: .trailing, spacing: Spacing.xxs) {
                        Text(tray.label).font(Typography.cardTitle)
                        (tray.filamentName().map { Text(verbatim: $0) } ?? Text("Empty")).font(Typography.meta).foregroundStyle(.secondary)
                    }
                } else {
                    (row.tray.map { Text(verbatim: PrintRules.fallbackLabel($0)) } ?? Text("Choose spool")).font(Typography.cardTitle)
                }
                Image(systemName: "chevron.up.chevron.down").font(Typography.meta).foregroundStyle(.secondary)
            }
            .frame(minHeight: Size.touchTarget)
        }
        .accessibilityLabel(spoken)
        .accessibilityHint("Choose another spool")
    }

    private func title(_ tray: PrintTray, block: TrayBlock?) -> String {
        let material = tray.filamentName() ?? String(localized: "empty")
        let other = block == nil && PrintRules.materialMismatch(filament: row.filament.type, tray: tray.material)
        return [tray.label, material, tray.colourName, block?.text, other ? String(localized: "Different material") : nil].compactMap { $0 }.joined(separator: " · ")
    }

    private func swatch(_ color: Color) -> some View {
        Circle()
            .fill(color)
            .overlay(Circle().strokeBorder(.secondary.opacity(0.5), lineWidth: 1))
            .frame(width: 24, height: 24)
            .accessibilityHidden(true)
    }

    private var spoken: String {
        var parts = [row.filament.type.isEmpty ? String(localized: "Unknown filament") : row.filament.type]
        if row.filament.usedGrams > 0 { parts.append(FilesFormat.weight(grams: row.filament.usedGrams)) }
        if let name = PrintRules.extruderName(row.filament.extruder) { parts.append(String(localized: "Extruder \(name)")) }
        if let tray = model.tray(for: row.tray) {
            parts.append(String(localized: "spool \(tray.label)"))
            parts.append(tray.material ?? String(localized: "empty"))
        } else {
            parts.append(String(localized: "no spool chosen yet"))
        }
        return parts.joined(separator: ", ")
    }
}
