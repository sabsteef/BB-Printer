import SwiftUI

/// "Timelapse | Modellen" as text tabs: the active one in the accent colour with a 2 pt underline.
struct FilesTabStrip: View {
    @Binding var selection: FilesModel.Folder
    private let order: [FilesModel.Folder] = [.timelapse, .models]

    var body: some View {
        HStack(spacing: Spacing.xl) {
            ForEach(order) { folder in
                let active = folder == selection
                Button { selection = folder } label: {
                    VStack(spacing: Spacing.xs) {
                        Text(folder.title).font(.body.weight(active ? .semibold : .regular))
                            .foregroundStyle(active ? Color.accentColor : .secondary)
                        Rectangle().fill(active ? Color.accentColor : .clear).frame(height: 2)
                    }
                    .frame(minHeight: Size.touchTarget, alignment: .bottom)
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(active ? .isSelected : [])
            }
            Spacer(minLength: 0)
        }
        .accessibilityElement(children: .contain)
    }
}
