import SwiftUI

struct FileRow: View {
    let file: PrinterFile

    private var symbol: String {
        switch file.kind {
        case .threeMF: "cube"
        case .gcode: "doc.text"
        case .avi, .mp4: "film"
        case .other: "doc"
        }
    }

    private var details: String {
        var parts = [FilesFormat.bytes(file.size)]
        if let modified = file.modified {
            parts.insert(modified.formatted(.dateTime.day().month(.abbreviated).year().hour().minute()), at: 0)
        }
        return parts.joined(separator: " · ")
    }

    var body: some View {
        HStack(spacing: Spacing.m) {
            Image(systemName: symbol)
                .font(.title2)
                .foregroundStyle(.secondary)
                .frame(width: Size.touchTarget)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: Spacing.xs) {
                Text(file.name)
                    .font(Typography.cardTitle)
                    .lineLimit(2)
                Text(details)
                    .font(Typography.meta)
                    .foregroundStyle(.secondary)
                if let printable = file.printable, file.isModel {
                    StatusChip(role: printable ? .success : .warning, text: printable ? String(localized: "Ready to print") : String(localized: "Not sliced"))
                }
            }
        }
        .frame(minHeight: Size.touchTarget)
        .accessibilityElement(children: .combine)
    }
}
