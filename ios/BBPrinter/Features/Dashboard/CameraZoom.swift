import SwiftUI

/// Pinch to zoom the camera picture, drag to look around while zoomed, double-tap to go back. Pure parts are tested.
nonisolated struct CameraZoom: Equatable {
    static let maxScale: CGFloat = 5
    static let doubleTapScale: CGFloat = 2.5

    private(set) var scale: CGFloat = 1
    private(set) var offset: CGSize = .zero

    var isZoomed: Bool { scale > 1.01 }

    /// The scale clamped to 1...maxScale, with the offset pulled back so the picture still covers the frame.
    static func clamped(scale: CGFloat, offset: CGSize, in size: CGSize) -> CameraZoom {
        let s = min(max(scale, 1), maxScale)
        let maxX = size.width * (s - 1) / 2
        let maxY = size.height * (s - 1) / 2
        var zoom = CameraZoom()
        zoom.scale = s
        zoom.offset = CGSize(width: min(max(offset.width, -maxX), maxX), height: min(max(offset.height, -maxY), maxY))
        return zoom
    }
}

/// Applies `CameraZoom` to its content. Dragging is only active while zoomed, so the page still scrolls and pages
/// otherwise; while zoomed a drag moves the picture.
struct CameraZoomModifier: ViewModifier {
    @State private var zoom = CameraZoom()
    @State private var base = CameraZoom()
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    func body(content: Content) -> some View {
        GeometryReader { proxy in
            content
                .frame(width: proxy.size.width, height: proxy.size.height)
                .scaleEffect(zoom.scale)
                .offset(zoom.offset)
                .frame(width: proxy.size.width, height: proxy.size.height)
                .clipped()
                .contentShape(.rect)
                .gesture(magnify(proxy.size))
                .highPriorityGesture(zoom.isZoomed ? pan(proxy.size) : nil)
                .onTapGesture(count: 2) { toggle(proxy.size) }
        }
    }

    private func magnify(_ size: CGSize) -> some Gesture {
        MagnifyGesture()
            .onChanged { value in
                zoom = CameraZoom.clamped(scale: base.scale * value.magnification, offset: base.offset, in: size)
            }
            .onEnded { _ in base = zoom }
    }

    private func pan(_ size: CGSize) -> some Gesture {
        DragGesture()
            .onChanged { value in
                let offset = CGSize(width: base.offset.width + value.translation.width,
                                    height: base.offset.height + value.translation.height)
                zoom = CameraZoom.clamped(scale: zoom.scale, offset: offset, in: size)
            }
            .onEnded { _ in base = zoom }
    }

    private func toggle(_ size: CGSize) {
        set(zoom.isZoomed ? CameraZoom() : CameraZoom.clamped(scale: CameraZoom.doubleTapScale, offset: .zero, in: size))
    }

    private func set(_ new: CameraZoom) {
        withAnimation(reduceMotion ? nil : .snappy) { zoom = new }
        base = new
    }
}
