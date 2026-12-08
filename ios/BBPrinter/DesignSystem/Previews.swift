import SwiftUI

#Preview("Design system", traits: .sizeThatFitsLayout) {
    ScrollView {
        VStack(alignment: .leading, spacing: Spacing.l) {
            HStack(spacing: Spacing.m) {
                StatTile(title: "Nozzle", temperature: .init(current: 120, target: 250)) { NozzleGlyph() }
                StatTile(title: "Bed", temperature: .init(current: 80, target: 40)) { Image(systemName: "square.grid.3x3.square") }
            }
            HStack { ForEach(StatusRole.allCases, id: \.self) { StatusChip(role: $0, text: "\($0)") } }
            HMSBanner(problem: HMSMessage(kind: "hms", code: "0500030000020070", wikiCode: "0500_0300_0002_0070",
                                          severity: .serious, text: "Voorbeeldmelding"))
            HStack(spacing: Spacing.m) {
                ActionTile(title: "Licht", action: {}) { Image(systemName: "lightbulb") }
                ActionTile(title: "Stop", role: .error, action: {}) { Image(systemName: "stop.fill") }
            }
            HStack { SpoolSlotGlyph(color: .orange).frame(width: 44, height: 44); NozzleGlyph(layout: .dual(activeID: 0)) }
        }
        .padding()
    }
}
