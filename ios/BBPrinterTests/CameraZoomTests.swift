import CoreGraphics
import Testing
@testable import BBPrinter

@Suite struct CameraZoomTests {
    private let frame = CGSize(width: 400, height: 225)

    @Test func `scale stays between 1 and the maximum`() {
        #expect(CameraZoom.clamped(scale: 0.4, offset: .zero, in: frame).scale == 1)
        #expect(CameraZoom.clamped(scale: 9, offset: .zero, in: frame).scale == CameraZoom.maxScale)
        #expect(!CameraZoom.clamped(scale: 1, offset: .zero, in: frame).isZoomed)
        #expect(CameraZoom.clamped(scale: 2, offset: .zero, in: frame).isZoomed)
    }

    @Test func `the picture cannot be dragged past its edges`() {
        let zoom = CameraZoom.clamped(scale: 2, offset: CGSize(width: 1000, height: -1000), in: frame)
        #expect(zoom.offset == CGSize(width: 200, height: -112.5))
    }

    @Test func `at scale 1 there is nothing to drag`() {
        #expect(CameraZoom.clamped(scale: 1, offset: CGSize(width: 50, height: 50), in: frame).offset == .zero)
    }
}
