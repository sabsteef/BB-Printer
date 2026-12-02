import SwiftUI

/// Full-bleed media area of the Devices page: page 1 the printer drawing with temperature pills, page 2 the live
/// camera. A running print switches to the camera; swiping goes back. The camera only runs while its page is shown.
struct MediaCard: View {
    let model: DashboardModel
    let status: PrinterStatus?
    let onTap: (ControlSheet) -> Void
    @State private var page = 0
    @State private var playRequested = false
    /// Written by the liveview settings (any / wifi / off); "wifi" is treated like "any" for now.
    @AppStorage("liveviewAutoplay") private var autoplay = "any"

    private var active: Bool { status?.jobState.isActive ?? false }

    var body: some View {
        VStack(spacing: Spacing.xs) {
            TabView(selection: $page) {
                PrinterMedia(status: status, onTap: onTap)
                    .opacity(model.printerOnline || status == nil ? 1 : 0.45)
                    .tag(0)
                cameraPage.tag(1)
            }
            .tabViewStyle(.page(indexDisplayMode: .never))
            .frame(height: 190)
            PageDots(count: 2, selected: page)
        }
        .padding(.bottom, Spacing.s)
        .background(LinearGradient(colors: [Palette.fill.color, Palette.page.color], startPoint: .top, endPoint: .bottom))
        .task(id: active) { page = active ? 1 : 0 }
    }

    @ViewBuilder private var cameraPage: some View {
        if page != 1 {
            Color.black
        } else if autoplay == "off" && !playRequested {
            Button { playRequested = true } label: {
                Label("Play camera", systemImage: "play.circle.fill")
                    .font(.headline).foregroundStyle(.white)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
            .background(Color.black)
        } else {
            CameraView(client: model.client, status: status, cornerRadius: 0)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(Color.black)
        }
    }
}
